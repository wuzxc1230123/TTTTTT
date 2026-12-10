<template>
  <div class="request-logs-panel">
    <!-- 说明条：明细的来龙去脉与保留期 -->
    <el-alert v-if="!props.supplierId" type="info" :closable="false" class="hint">{{ $t(props.portal ? 'nasub.requestLogs.hintPortal' : 'nasub.requestLogs.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 布局与密钥管理页同一副骨架：ProTable 卡片 + search 槽筛选。
             端点是游标续页（日志没有总数），paginated 关掉 ProTable 自带的
             页码器，游标状态由本面板自己持有（见下）。 -->
        <ProTable :table="table" row-key="logKey" :paginated="false" :panels="!props.supplierId">
          <template #search>
            <el-form-item :label="$t(props.portal ? 'nasub.requestLogs.identifier' : 'nasub.requestLogs.label')">
              <el-input
                v-model="table.query.label"
                clearable
                :placeholder="$t('nasub.requestLogs.labelPh')"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item v-if="!props.portal" :label="$t('nasub.requestLogs.model')">
              <el-input
                v-model="table.query.model"
                clearable
                :placeholder="$t('nasub.requestLogs.modelPh')"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item v-if="props.portal" :label="$t('nasub.requestLogs.category')">
              <el-input v-model="table.query.channelType" clearable :placeholder="$t('nasub.requestLogs.categoryPh')" />
            </el-form-item>
            <el-form-item v-if="props.portal && !props.supplierId" :label="$t('nasub.keysPortal.supplier')">
              <el-input v-model="table.query.supplier" clearable :placeholder="$t('nasub.keysPortal.supplierPh')" />
            </el-form-item>
            <!-- 时间范围必填——范围是排序与裁剪的把手；单次最多 30 天（同
                 保留期），超了按终点收窄并提示 -->
            <el-form-item :label="$t('nasub.requestLogs.time')" class="is-wide">
              <el-date-picker
                v-model="range"
                type="datetimerange"
                value-format="X"
                :clearable="false"
                :disabled-date="disabledDate"
                @change="onRangeChange"
              />
            </el-form-item>
          </template>

          <template #toolbar>
            <span class="range-hint">{{ $t('nasub.requestLogs.rangeHint') }}</span>
          </template>

          <!-- 平铺明细：一条有归属的消费日志一行，时间倒序；行上带着它所属
               标签（批次名 / #主表行）与提交人。 -->
          <el-table-column v-if="props.portal && !props.supplierId" :label="$t('nasub.keysPortal.supplier')" prop="ownerName" min-width="150">
            <template #default="{ row }">
              {{ row.ownerName }}
              <el-tag v-if="row.ownerIsSubSupplier" size="small" type="info">{{ $t('nasub.keysPortal.subSupplier') }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.batchName')" min-width="170">
            <template #default="{ row }">
              <div>{{ row.supplyLabel || '—' }}</div>
              <div class="sub-line">#{{ row.supplyKeyId }}</div>
            </template>
          </el-table-column>
          <el-table-column v-if="props.portal" :label="$t('nasub.requestLogs.category')" min-width="130">
            <template #default="{ row }">{{ row.channelTypeName || row.channelType || '—' }}</template>
          </el-table-column>
          <el-table-column v-if="props.supplierId" :label="$t('nasub.keysPortal.pushModels')" min-width="180" show-overflow-tooltip>
            <template #default="{ row }">{{ row.pushModels?.join(', ') || '—' }}</template>
          </el-table-column>
          <el-table-column v-if="!props.portal" :label="$t('nasub.requestLogs.colTime')" min-width="165">
            <template #default="{ row }">{{ fmtTime(row.createdAt) }}</template>
          </el-table-column>
          <el-table-column v-if="!props.portal" :label="$t('nasub.requestLogs.colSite')" prop="siteName" min-width="130" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.requestLogs.model')" prop="modelName" min-width="180" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.requestLogs.tokensInOut')" min-width="140">
            <template #default="{ row }">{{ num(row.promptTokens) }} / {{ num(row.completionTokens) }}</template>
          </el-table-column>
          <!-- 额度五位小数，与密钥消耗列同口径 -->
          <el-table-column :label="$t('nasub.requestLogs.used')" min-width="120">
            <template #default="{ row }">${{ money(row.quotaUsd) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.useTime')" prop="useTime" min-width="90" />
          <el-table-column v-if="!props.portal" :label="$t('nasub.requestLogs.owner')" prop="ownerName" min-width="110" show-overflow-tooltip />

          <template #empty>
            <el-empty :description="$t('nasub.requestLogs.empty')" />
          </template>

          <!-- 游标翻页（在 ProTable 卡片的 footer 里）：日志没有总数（数大
               范围的行数正是日志表不该跑的查询），只有「上一页 / 下一页」
               和页码。 -->
          <template #footer>
            <div class="pager">
              <span class="muted">
                {{ $t('nasub.requestLogs.page', { n: page }) }}<template v-if="table.rows.length"> · {{ $t('nasub.requestLogs.rowsOnPage', { n: table.rows.length }) }}</template>
                <span class="hint">{{ $t('nasub.requestLogs.pagerHint') }}</span>
              </span>
              <div class="pager-actions">
                <span class="muted">{{ $t('nasub.requestLogs.pageSize') }}</span>
                <el-select v-model="pageSize" class="size-select" @change="table.getList()">
                  <el-option v-for="n in [20, 50, 100, 200]" :key="n" :label="n" :value="n" />
                </el-select>
                <el-button :disabled="page <= 1 || table.loading" @click="go(-1)">{{ $t('nasub.requestLogs.prev') }}</el-button>
                <el-button :disabled="!next || table.loading" @click="go(1)">{{ $t('nasub.requestLogs.next') }}</el-button>
              </div>
            </div>
          </template>
        </ProTable>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { fmtSecond, money } from '@/utils/format'
import { listAdminLogs, listPortalLogs, type AdminLogItem, type AdminLogCursor } from '@/api/nasub'

/**
 * 「请求日志」平铺面板，两个入口共用：后台「请求日志」（配置与运
 * 维目录，portal=false，全库）与工作台「请求日志」（渠道目录，portal=
 * true，家族口径——供应商=自己+名下子供应商，子供应商=仅自己，可见集
 * 由服务端写死）。一条有归属的消费日志一行（标签 / 时间 / 站点 / 模型 /
 * Tokens / 额度 / 耗时 / 提交人）。数据是 worker 从站点日志导出流抄进
 * 应用库的有归属消费日志，只保留 30 天。与密钥页「按提交收窄」的请求
 * 日志互为补充——这里是平铺的检索面。
 *
 * 翻页是游标续页（没有总数），useTable 的页码器派不上用场：paginated 关
 * 掉（不送 pageIndex/pageSize 的页码语义，limit 由本面板管），游标状态
 * （页号、每页起点、下一页游标）由 api 闭包自己持有——筛选条件
 * （label/model/范围/每页条数）一变，闭包识别出是新的查询就回到第一
 * 页；只有翻页按钮在条件不变的前提下推进游标。
 */
defineOptions({ name: 'NaSubRequestLogsPanel' })

/** portal 模式走 /nasub/portal/…：服务端把可见集写死为调用者的家族。 */
const props = defineProps<{ portal?: boolean; supplierId?: number }>()

/** portal 模式走工作台端点，否则走后台端点。 */
const listLogs = props.portal ? listPortalLogs : listAdminLogs

const { t } = useI18n()

// 提交人筛选项：家族成员（自己 + 名下子供应商）——子供应商的家族只有
// 自己一人，筛选项随之隐藏。仅 portal 模式需要；后台面是全库清单，暂
// 不按提交人收窄。
// 保留期、单次查询的上限、日期选择器能选到的最早日期，是同一个数（天）：
// 后端拒绝更宽的范围，页面上干脆不给选。
const KEEP_DAYS = 30

const day = 86400

const nowSec = () => Math.floor(Date.now() / 1000)

// 时间范围（unix 秒，左闭右开）：默认就是整段保留期
const range = ref<[number, number]>([nowSec() - KEEP_DAYS * day, nowSec()])

// 保留期之前的日期没有数据，选了也是空；选得到的范围因此不会超过上限
const disabledDate = (d: Date) => d.getTime() < (nowSec() - KEEP_DAYS * day) * 1000 || d.getTime() > Date.now()

const num = (v: unknown) => Number(v ?? 0).toLocaleString()
// 逐请求行：时间到秒——同一分钟内多条请求无法分辨（fmtSecond 同口径）。
const fmtTime = (sec?: number) => (sec ? fmtSecond(sec * 1000) : '—')

// ---- 游标状态（api 闭包持有；useTable 只管 loading/rows/并发去序） ----
const pageSize = ref(20)
const page = ref(1)
const next = ref<AdminLogCursor | null>(null)
/** 每一页的起点游标：第 1 页没有（从最新一条起），第 n 页 = 第 n−1 页的 next。 */
let cursors: (AdminLogCursor | null)[] = [null]
/** 上一次请求的查询指纹：条件变了就是新查询，回第一页。 */
let lastKey = ''

/** 行键：日志幂等键三件套拼一个（行没有单一 id 列）。 */
const rowKeyOf = (r: AdminLogItem) => `${r.siteId}-${r.createdAt}-${r.logId}`

const table = useTable<AdminLogItem & { logKey: string }, { label?: string; model?: string; channelType?: string; supplier?: string }>({
  paginated: false,
  idKey: 'logKey',
  api: async q => {
    const key = `${props.supplierId || ''}|${q.label || ''}|${q.model || ''}|${q.channelType || ''}|${q.supplier || ''}|${range.value[0]}|${range.value[1]}|${pageSize.value}`
    if (key !== lastKey) {
      lastKey = key
      cursors = [null]
      page.value = 1
    }
    const cursor = cursors[page.value - 1] ?? null
    const res = await listLogs({
      start: range.value[0], end: range.value[1],
      owner: props.portal ? props.supplierId : undefined,
      label: (q.label || '').trim() || undefined,
      modelName: (q.model || '').trim() || undefined,
      channelType: props.portal ? q.channelType?.trim() || undefined : undefined,
      supplier: props.portal ? q.supplier?.trim() || undefined : undefined,
      cursorAt: cursor?.createdAt,
      cursorLogId: cursor?.logId,
      cursorSiteId: cursor?.siteId,
      limit: pageSize.value
    })
    next.value = res.data?.next ?? null
    // useTable 的非分页形态读数组：把 {list, next} 折成它要的行集合
    // （行键随行带上），next 留在本面板供「下一页」按钮用。
    return { ...res, data: (res.data?.list ?? []).map(r => ({ ...r, logKey: rowKeyOf(r) })) }
  },
  onError: () => {
    // 拦截器已报错；useTable 已把行清空。下一页游标作废，本页的起点游标
    // 不动——翻回去还能重来。
    next.value = null
  }
})

function go(dir: 1 | -1) {
  if (dir === 1) {
    if (!next.value) return
    cursors[page.value] = next.value
    page.value++
  } else {
    if (page.value <= 1) return
    page.value--
  }
  void table.getList()
}

/** 把范围收窄到上限内（以终点为准）并提示。 */
function clampRange() {
  const cap = KEEP_DAYS * day
  const [, end] = range.value
  if (end - range.value[0] <= cap) return
  range.value = [end - cap, end]
  ElMessage.warning(t('nasub.requestLogs.rangeClamped', { days: KEEP_DAYS }))
}

function onRangeChange() {
  clampRange()
  void table.search()
}
</script>

<style lang="scss" scoped>
.request-logs-panel .hint {
  margin-bottom: 12px;
}

.range-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.sub-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  margin-top: 2px;
}

.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  font-size: 13px;
}

.pager-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.size-select { width: 90px; }

.muted { color: var(--el-text-color-secondary); }

.hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  margin-left: 10px;
}
</style>
