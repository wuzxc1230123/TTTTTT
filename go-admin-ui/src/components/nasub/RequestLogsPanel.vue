<template>
  <div class="request-logs-panel">
    <!-- 说明条：明细的来龙去脉与保留期 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.requestLogs.hintPortal') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 布局与密钥管理页同一副骨架：ProTable 卡片 + search 槽筛选。
             端点是游标续页（日志没有总数），paginated 关掉 ProTable 自带的
             页码器，游标状态由本面板自己持有（见下）。 -->
        <ProTable :table="table" row-key="logKey" :paginated="false">
          <template #search>
            <!-- 供应商/标签走文本框（回车或搜索按钮即查，清空即查；后端
                 ownerName/label 都是家族内模糊），供应商项仍按家族人数显隐
                 （只有自己时没有可筛的提交人）；分类下拉候选=全量目录（见
                 script），与密钥管理页同一份来源 -->
            <el-form-item v-if="family.length > 1" :label="$t('nasub.keysPortal.supplier')">
              <el-input
                v-model="table.query.supplier"
                clearable
                :placeholder="$t('nasub.keysPortal.supplierPh')"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.identifier')">
              <el-input
                v-model="table.query.label"
                clearable
                :placeholder="$t('nasub.requestLogs.labelPh')"
                @clear="table.search()"
              />
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.category')">
              <el-select
                v-model="table.query.channelType"
                clearable
                filterable
                :placeholder="$t('nasub.keysPortal.statusAll')"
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

          <!-- 平铺明细：一条有归属的消费日志一行，时间倒序；行上带着它所属
               标签（批次名 / #主表行）与提交人。 -->
          <el-table-column :label="$t('nasub.keysPortal.supplier')" prop="ownerName" min-width="150" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.requestLogs.batchName')" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">{{ row.supplyLabel || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.category')" min-width="130">
            <template #default="{ row }">{{ row.channelTypeName || row.channelType || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.requestLogs.model')" prop="modelName" min-width="180" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.requestLogs.tokensInOut')" min-width="140">
            <template #default="{ row }">{{ num(row.promptTokens) }} / {{ num(row.completionTokens) }}</template>
          </el-table-column>
          <!-- 额度五位小数，与密钥消耗列同口径 -->
          <el-table-column :label="$t('nasub.requestLogs.used')" min-width="120">
            <template #default="{ row }">${{ money(row.quotaUsd) }}</template>
          </el-table-column>
          <!-- 站点请求时间，与后台请求日志页同款 -->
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
import {
  listPortalLogs, listPortalFamily, listChannelTypeCatalog, listSupplyKeyOptions,
  type AdminLogItem, type AdminLogCursor, type FamilyMember
} from '@/api/nasub'

/** 工作台请求日志页面专用面板，独立维护展示与查询逻辑。 */
defineOptions({ name: 'NaSubRequestLogsPanel' })

const listLogs = listPortalLogs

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

// ---- 筛选候选 ----
// 供应商/标签是文本框（后端 supplier/label 都是家族内模糊），无候选；供
// 应商项显隐看家族人数（只有自己时没有可筛的提交人）。分类下拉首选全量
// 目录（/channel-type-options，启用停用都出——筛的是历史提交，分类退场
// 也要能筛；不是上传页那张上号白名单）；工作台的全量目录端点不在旧后端
// 镜像里时退回上号选项，下拉不至于空着，后端补齐路由后自动升级为全量。
const family = ref<FamilyMember[]>([])
const types = ref<Array<{ value: string; name: string }>>([])

onMounted(async() => {
  try {
    family.value = (await listPortalFamily()).data ?? []
  } catch { /* 拦截器已报错 */ }
  try {
    types.value = (await listChannelTypeCatalog()).data ?? []
  } catch {
    try {
      types.value = (await listSupplyKeyOptions()).data ?? []
    } catch { /* 拦截器已报错 */ }
  }
})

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

const table = useTable<AdminLogItem & { logKey: string }, { label?: string; channelType?: string; supplier?: string }>({
  paginated: false,
  idKey: 'logKey',
  api: async q => {
    const key = `${q.supplier || ''}|${q.label || ''}|${q.channelType || ''}|${range.value[0]}|${range.value[1]}|${pageSize.value}`
    if (key !== lastKey) {
      lastKey = key
      cursors = [null]
      page.value = 1
    }
    const cursor = cursors[page.value - 1] ?? null
    const res = await listLogs({
      start: range.value[0], end: range.value[1],
      supplier: q.supplier?.trim() || undefined,
      label: (q.label || '').trim() || undefined,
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
