<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <!-- 筛选只留时间 + 操作人：动作/目标/结果不再单列筛选，直接读「操作内容」 -->
          <template #search>
            <el-form-item :label="$t('nasub.auditLogs.actor')">
              <el-input v-model="table.query.actorName" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.auditLogs.time')" class="is-wide">
              <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" @change="table.search()" />
            </el-form-item>
          </template>

          <!-- 三列都用 min-width：剩余宽度按比例分摊（165:150:420），
               操作内容不再独占全部弹性空间 -->
          <el-table-column :label="$t('nasub.auditLogs.time')" min-width="165">
            <template #default="{ row }">{{ fmtSecond(row.created_at) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.auditLogs.actor')" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">{{ row.actor_name || ('#' + row.actor_id) }}</template>
          </el-table-column>
          <!-- 主列：一句话说清「谁对什么数据做了什么」，关键事实另起一行小字；
               点开看全部字段 -->
          <el-table-column :label="$t('nasub.auditLogs.contentCol')" min-width="420">
            <template #default="{ row }">
              <div class="content" @click="openDetail(row)">
                <div class="content-head">
                  <span class="content-main">{{ contentPrimary(row) }}</span>
                  <el-tag v-if="!row.success" size="small" type="danger" disable-transitions>
                    {{ $t('nasub.auditLogs.failure') }}
                  </el-tag>
                </div>
                <div v-if="rowFacts(row).length" class="content-facts">
                  {{ rowFacts(row).join(' · ') }}
                </div>
              </div>
            </template>
          </el-table-column>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 详情弹窗：一行的全部已知事实（http_method/route/status/query/ip/
         耗时 + 服务层附加的业务字段）；值原样展示，密文本就不出库 -->
    <el-dialog v-model="detail.open" width="560px" top="6vh" append-to-body class="ga-dlg">
      <template #header>
        <span>{{ $t('nasub.auditLogs.detailTitle') }}</span>
      </template>
      <div v-if="detail.row" class="detail-body">
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item :label="$t('nasub.auditLogs.actor')">{{ detail.row.actor_name || ('#' + detail.row.actor_id) }}</el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.auditLogs.actionCol')">{{ actionLabel(detail.row.action) }}</el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.auditLogs.targetCol')">
            {{ targetLabel(detail.row.target) }}<span v-if="detail.row.target_id"> #{{ detail.row.target_id }}</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.auditLogs.result')">
            <el-tag size="small" :type="detail.row.success ? 'success' : 'danger'" disable-transitions>
              {{ detail.row.success ? $t('nasub.auditLogs.success') : $t('nasub.auditLogs.failure') }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.auditLogs.time')">{{ fmtSecond(detail.row.created_at) }}</el-descriptions-item>
          <el-descriptions-item v-for="(v, k) in detail.row.detail" :key="k" :label="detailLabel(String(k))">
            <!-- 对象值按 JSON 编辑器同款排版读：缩进 2 格 + 语法着色；标量原样 -->
            <pre v-if="isObject(v)" class="detail-json" v-html="jsonHtml(v)" />
            <template v-else>{{ detailValue(v) }}</template>
          </el-descriptions-item>
        </el-descriptions>
        <div v-if="!detail.row.detail || Object.keys(detail.row.detail).length === 0" class="form-hint">
          {{ $t('nasub.auditLogs.noDetail') }}
        </div>
      </div>
      <template #footer>
        <el-button @click="detail.open = false">{{ $t('common.close') }}</el-button>
      </template>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { fmtSecond } from '@/utils/format'
import { highlightJson } from '@/utils/jsonHighlight'
import { listAuditLogs, type AuditLogRow } from '@/api/nasub'
import { channelTypeOf } from '@/constants/nasubChannelTypes'

// 操作日志（供货管理 · 后台专用）：nasub_audit_log 的查询页。数据来自
// 两层记录——服务层埋点（channel.create 等富业务字段）+ 审计中间件兜底
// （pool.test、未来新接口的 http.<method> 降级行）。供应商不进这一页。
// 展示学 New API 日志：一行一件事，主文案读出「动作 + 对象」，关键明细
// （类型/数量/金额/错误原因…）平铺在行内，完整字段进详情弹窗。
defineOptions({ name: 'NaSubAdminAuditLogs' })

const { t } = useI18n()

const day = 86400
const range = ref<[string, string]>([
  String(Math.floor(Date.now() / 1000 - 7 * day)),
  String(Math.floor(Date.now() / 1000))
])

// 已知动作 → i18n 键（未知动作/降级行原值显示）
const ACTION_KEYS: Record<string, string> = {
  'channel.create': 'channelCreate', 'channel.test': 'channelTest', 'channel.status': 'channelStatus',
  'channel.edit': 'channelEdit', 'channel.rate': 'channelRate', 'channel.placement_retry': 'channelPlacementRetry',
  'channel.push': 'channelPush', 'channel.create_compensate': 'channelCompensate',
  'pool.create': 'poolCreate', 'pool.update': 'poolUpdate', 'pool.test': 'poolTest',
  'template.create': 'templateCreate', 'template.update': 'templateUpdate',
  'template.status': 'templateStatus', 'template.delete': 'templateDelete',
  'user.create_supplier': 'userCreate', 'user.supplier': 'userSupplier',
  'user.unsupplier': 'userUnsupplier', 'user.backend_forbidden': 'userForbidden',
  'user.workspace_without_profile': 'workspaceNoProfile',
  'settlement.create': 'settlementCreate', 'settlement.statement': 'settlementStatement',
  'type_models.save': 'typeModelsSave', 'auth.proof': 'authProof',
  'channel_groups.save': 'channelGroupsSave', 'channel_groups.status': 'channelGroupsStatus',
  'channel_groups.delete': 'channelGroupsDelete',
  'channel.disable_cascade': 'channelDisableCascade'
}
const TARGET_KEYS: Record<string, string> = {
  channel: 'channel', pool: 'pool', template: 'template', user: 'user',
  settlement: 'settlement', type_model: 'typeModel', channel_group: 'channelGroup', route: 'route', proof: 'proof'
}
// 详情弹窗的 http 兜底字段名
const DETAIL_KEYS: Record<string, string> = {
  http_method: 'method', http_route: 'route', http_status: 'status',
  query: 'query', ip: 'ip', latency_ms: 'latency', error: 'error'
}

const actionLabel = (a: string) => {
  const key = ACTION_KEYS[a]
  return key ? t('nasub.auditLogs.actions.' + key) : a
}
const targetLabel = (tp: string) => {
  const key = TARGET_KEYS[tp]
  return key ? t('nasub.auditLogs.targets.' + key) : (tp || '—')
}
const detailLabel = (k: string) => {
  const key = DETAIL_KEYS[k]
  return key ? t('nasub.auditLogs.detailKeys.' + key) : k
}
const detailValue = (v: unknown) => (typeof v === 'object' && v !== null ? JSON.stringify(v) : String(v))

/** 对象值 → 缩进 2 格 + 语法着色（highlightJson 先转义，v-html 安全）；解析失败按原文。 */
const isObject = (v: unknown) => (typeof v === 'object' && v !== null)
const jsonHtml = (v: unknown) => {
  const text = isObject(v) ? JSON.stringify(v, null, 2) : String(v)
  return highlightJson(text)
}

const typeName = (v: unknown) => channelTypeOf(Number(v)).name

// 行内事实（按对读者的价值排序，缺的不出）：key → [i18n 键, 格式化]
const FACTS: Array<[string, string, (v: unknown) => string]> = [
  ['error', 'error', String],
  ['type', 'type', typeName],
  ['channel_type', 'channelType', typeName],
  ['models', 'models', String],
  ['mode', 'mode', String],
  ['count', 'count', String],
  ['deduped', 'deduped', String],
  // 渠道数：批次启停记的是批内渠道数，级联停用记的是这次停下多少条
  ['channels', 'channels', String],
  ['pools', 'pool', String],
  ['supplies', 'supplies', String],
  ['to', 'to', v => (v ? t('nasub.auditLogs.facts.on') : t('nasub.auditLogs.facts.off'))],
  ['username', 'username', String],
  ['user_id', 'user', v => '#' + v],
  ['amount_usd', 'amount', v => '$' + v],
  ['pool_id', 'pool', v => '#' + v],
  ['via', 'via', String],
  ['ip', 'ip', String]
]

const detailOf = (row: AuditLogRow) => (row.detail || {}) as Record<string, unknown>
const isFallback = (row: AuditLogRow) => String(row.action).startsWith('http.')

// 主文案：业务行动作 + 对象（多目标只报数量，id 在详情里）；
// 中间件降级行没有业务语义，直接读 METHOD + 路由
const contentPrimary = (row: AuditLogRow) => {
  const d = detailOf(row)
  if (isFallback(row)) {
    return `${d.http_method || row.action} ${d.http_route || ''}`.trim()
  }
  const tgt = targetLabel(row.target)
  const ids = String(row.target_id || '')
  if (!tgt || tgt === '—') return actionLabel(row.action)
  if (!ids) return `${actionLabel(row.action)} ${tgt}`
  const list = ids.split(',')
  const obj = list.length > 1 ? `${tgt} ×${list.length}` : `${tgt} #${ids}`
  return `${actionLabel(row.action)} ${obj}`
}

// 行内关键事实；降级行补 http 兜底字段（method/route 已在主文案）
const rowFacts = (row: AuditLogRow): string[] => {
  const d = detailOf(row)
  const out: string[] = []
  for (const [k, labelKey, fmt] of FACTS) {
    const v = d[k]
    if (v === undefined || v === null || v === '') continue
    out.push(t('nasub.auditLogs.facts.' + labelKey) + ' ' + fmt(v))
  }
  if (isFallback(row)) {
    if (d.http_status !== undefined) out.push(t('nasub.auditLogs.detailKeys.status') + ' ' + d.http_status)
    if (d.latency_ms !== undefined) out.push(t('nasub.auditLogs.detailKeys.latency') + ' ' + d.latency_ms)
    if (d.query) out.push(t('nasub.auditLogs.detailKeys.query') + ' ' + d.query)
  }
  return out
}

// ── 列表（服务端分页；start/end 跟时间选择器走；重置由 ProTable 自带） ──
const table = useTable<AuditLogRow, { actorName?: string }>({
  api: q => listAuditLogs({
    actor_name: q.actorName || undefined,
    start: range.value[0], end: range.value[1],
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({ actorName: undefined })
})

// ── 详情弹窗 ──
const detail = reactive<{ open: boolean; row: AuditLogRow | null }>({ open: false, row: null })
const openDetail = (row: AuditLogRow) => {
  detail.row = row
  detail.open = true
}
</script>

<style lang="scss" scoped>
/* 主列：动作对象一行、行内事实另起一行小字，点开详情。行 hover 反馈：
   整行可点，光标停上去要有回应，不然看上去只是文字。 */
.content {
  padding: 2px 0;
  cursor: pointer;
  border-radius: var(--ga-radius-sm);
  transition: background-color 0.15s ease;
}

:deep(.el-table__row:hover) .content {
  background: var(--ga-bg-hover);
}

.content-head {
  display: flex;
  align-items: center;
  gap: 6px;
}

.content-main { font-weight: 500; }

.content-facts {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}

.detail-body { padding: 0 4px; }

/* 对象值（JSON）按编辑器同款排版读；着色语义与 JsonCodeArea 同一套 */
.detail-json {
  /* 着色语义与 JsonCodeArea 同一套：色相统一走 tokens.css 的 --ga-json-* */
  --dj-str: var(--ga-json-str);
  --dj-num: var(--ga-json-num);
  --dj-lit: var(--ga-json-lit);

  margin: 0;
  padding: 6px 8px;
  background: var(--ga-bg-subtle);
  border-radius: var(--ga-radius-sm);
  font-family: var(--ga-font-mono);
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
}

:global(html.dark) .detail-json {
  --dj-str: var(--ga-json-str);
  --dj-num: var(--ga-json-num);
  --dj-lit: var(--ga-json-lit);
}

.detail-json :deep(.tok-key) { color: var(--el-color-primary); }
.detail-json :deep(.tok-str) { color: var(--dj-str); }
.detail-json :deep(.tok-num) { color: var(--dj-num); }
.detail-json :deep(.tok-bool),
.detail-json :deep(.tok-null) { color: var(--dj-lit); }
.detail-json :deep(.tok-punct) { color: var(--ga-text-2); }
</style>
