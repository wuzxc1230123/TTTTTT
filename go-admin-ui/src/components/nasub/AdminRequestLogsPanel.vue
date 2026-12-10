<template>
  <div class="request-logs-panel">
    <!-- 说明条：明细的来龙去脉与保留期 -->
    <el-alert v-if="!props.ownerId" type="info" :closable="false" class="hint">{{ $t('nasub.requestLogs.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 布局与密钥管理页同一副骨架：ProTable 卡片 + search 槽筛选。
             端点是游标续页（日志没有总数），paginated 关掉 ProTable 自带的
             页码器，游标状态由本面板自己持有（见下）。 -->
        <ProTable :table="table" row-key="logKey" :paginated="false" :panels="!props.ownerId">
          <template #search>
            <el-form-item :label="$t('nasub.requestLogs.identifier')">
              <el-input
                v-model="table.query.label"
                clearable
                :placeholder="$t('nasub.requestLogs.labelPh')"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item :label="$t('nasub.uploadKeys.colChannelName')">
              <el-input
                v-model="table.query.channelName"
                clearable
                :placeholder="$t('nasub.uploadKeys.searchChannelPh')"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item :label="$t('nasub.uploadKeys.colSite')">
              <el-input
                v-model="table.query.siteName"
                clearable
                :placeholder="$t('nasub.uploadKeys.searchSitePh')"
                @clear="table.search()"
              />
            </el-form-item>
            <!-- 分类筛选：后台面走管理目录下拉（工作台面保留手输——管理目录
                 端点被 SupplierGuard 挡在供应商门外） -->
            <el-form-item :label="$t('nasub.requestLogs.category')">
              <el-select
                v-model="table.query.channelType"
                clearable
                :placeholder="$t('nasub.uploadKeys.stateAll')"
                @change="table.search()"
              >
                <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
              </el-select>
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

          <!-- 一条消费日志一行，所有管理入口使用一致的展示列。 -->
          <!-- 标签只显名称：主表行 id（#supplyKeyId）是排查用的锚，列上不占位 -->
          <el-table-column :label="$t('nasub.requestLogs.batchName')" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">{{ row.supplyLabel || '—' }}</template>
          </el-table-column>
          <!-- 渠道名是站点侧推送名；渠道行不在了（密钥行已撤）给空 -->
          <el-table-column :label="$t('nasub.uploadKeys.colChannelName')" prop="channelName" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">{{ row.channelName || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.category')" min-width="130">
            <template #default="{ row }">{{ row.channelTypeName || row.channelType || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="110" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.requestLogs.model')" prop="modelName" min-width="180" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.requestLogs.tokensInOut')" min-width="140">
            <template #default="{ row }">{{ num(row.promptTokens) }} / {{ num(row.completionTokens) }}</template>
          </el-table-column>
          <!-- 额度五位小数，与密钥消耗列同口径 -->
          <el-table-column :label="$t('nasub.requestLogs.used')" min-width="120">
            <template #default="{ row }">${{ money(row.quotaUsd) }}</template>
          </el-table-column>
          <!-- 时间：站点请求时间（与筛选的「时间范围」同口径，unix 秒随行） -->
          <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="createdAt" min-width="160">
            <template #default="{ row }">
              <DateCell :value="row.createdAt ? row.createdAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.useTime')" prop="useTime" min-width="90" />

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
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import { useTable } from '@/composables'
import { money } from '@/utils/format'
import { listAdminLogs, listChannelTypes, type AdminLogItem, type AdminLogCursor, type ChannelTypeItem } from '@/api/nasub'

/** 后台全量请求日志，独立于工作台及子供应商弹窗的展示配置。 */
defineOptions({ name: 'NaSubAdminRequestLogsPanel' })

const props = defineProps<{ ownerId?: number; includeChildren?: boolean }>()

const listLogs = listAdminLogs

const { t } = useI18n()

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

const table = useTable<AdminLogItem & { logKey: string }, { label?: string; channelName?: string; siteName?: string; channelType?: string }>({
  paginated: false,
  idKey: 'logKey',
  api: async q => {
    const key = `${props.ownerId || ''}|${props.includeChildren || false}|${q.label || ''}|${q.channelName || ''}|${q.siteName || ''}|${q.channelType || ''}|${range.value[0]}|${range.value[1]}|${pageSize.value}`
    if (key !== lastKey) {
      lastKey = key
      cursors = [null]
      page.value = 1
    }
    const cursor = cursors[page.value - 1] ?? null
    const res = await listLogs({
      start: range.value[0], end: range.value[1],
      owner: props.includeChildren ? undefined : props.ownerId,
      familyOwner: props.includeChildren ? props.ownerId : undefined,
      label: (q.label || '').trim() || undefined,
      channelName: (q.channelName || '').trim() || undefined,
      siteName: (q.siteName || '').trim() || undefined,
      channelType: q.channelType?.trim() || undefined,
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

// 分类下拉选项：管理目录（仅后台面拉取——工作台面没有这门）
const types = ref<ChannelTypeItem[]>([])
onMounted(async() => {
  try {
    types.value = (await listChannelTypes()).data ?? []
  } catch { /* 拦截器已上报 */ }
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
