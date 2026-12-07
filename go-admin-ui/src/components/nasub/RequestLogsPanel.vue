<template>
  <el-row :gutter="16">
    <el-col :span="24" :xs="24">
      <!-- 布局与「操作日志」页同一副骨架：ProTable 卡片 + search 槽筛选 +
           footer 槽翻页。端点是游标续页（日志没有总数），所以 paginated 关掉
           ProTable 自带的页码器，游标状态由本面板自己持有（见下）。 -->
      <ProTable :table="table" :paginated="false">
        <template #search>
          <el-form-item :label="$t('nasub.requestLogs.batch')">
            <el-input
              v-model="table.query.label"
              clearable
              :placeholder="$t('nasub.requestLogs.labelPh')"
              @keyup.enter="table.search()"
              @clear="table.search()"
            />
          </el-form-item>
          <el-form-item :label="$t('nasub.portal.colModels')">
            <el-input
              v-model="table.query.model"
              clearable
              :placeholder="$t('nasub.requestLogs.modelPh')"
              @keyup.enter="table.search()"
              @clear="table.search()"
            />
          </el-form-item>
          <!-- 时间范围必填——明细表按天分区，范围是分区裁剪的前提；单次最多
               15 天，超了按终点收窄并提示 -->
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

        <!-- 平铺明细：一条有归属的消费日志一行，时间倒序；行上带着它所属批次
             （名称 / #id）与请求发生时的归属人。 -->
        <el-table-column :label="$t('nasub.requestLogs.batchName')" min-width="170">
          <template #default="{ row }">
            <div>{{ row.supply_label || '—' }}</div>
            <div class="sub-line">#{{ row.supply_id }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.requestLogs.requestId')" prop="log_id" width="110" />
        <el-table-column :label="$t('nasub.requestLogs.colTime')" width="165">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.requestLogs.type')" width="80">
          <template #default="{ row }">
            <el-tag :type="row.type === 2 ? 'success' : 'info'" size="small" disable-transitions>
              {{ $t('nasub.requestLogs.consume') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.colModels')" prop="model_name" min-width="180" show-overflow-tooltip />
        <el-table-column :label="$t('nasub.requestLogs.tokensInOut')" min-width="140">
          <template #default="{ row }">{{ num(row.prompt_tokens) }} / {{ num(row.completion_tokens) }}</template>
        </el-table-column>
        <!-- 额度 5 位小数，与渠道消耗列同口径 -->
        <el-table-column :label="$t('nasub.requestLogs.used')" min-width="120">
          <template #default="{ row }">${{ money(row.used) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.requestLogs.useTime')" prop="use_time" width="90" />
        <el-table-column :label="$t('nasub.channels.owner')" min-width="110">
          <template #default="{ row }">{{ row.owner_name || ('#' + row.owner_user_id) }}</template>
        </el-table-column>

        <template #empty>
          <el-empty :description="$t('nasub.requestLogs.empty')" />
        </template>

        <!-- 游标翻页（在 ProTable 卡片的 footer 里，与操作日志页的脚注同位）：
             日志没有总数（数大范围的行数正是日志表不该跑的查询），只有
             「上一页 / 下一页」和页码。 -->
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
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { fmtSecond } from '@/utils/format'
import {
  listRequestLogs, listOwnRequestLogs,
  type RequestLogRow, type RequestLogCursor
} from '@/api/nasub'

/**
 * 「请求日志」页：直接平铺读明细——一条有归属的消费日志一行（批次名称 /
 * 请求 ID / 时间 / 类型 / 模型 / Tokens / 额度 / 耗时 / 归属人）。数据是
 * worker 从站点日志导出流抄进应用库的有归属的消费日志，只保留 15 天。
 * 两个入口共用本组件：后台读调用者可见集（管理员=全部），工作台读
 * 「自己 + 子供应商」（服务端写死家族口径）——都没有归属人筛选，可见面
 * 由服务端定。
 *
 * 翻页是游标续页（没有总数），useTable 的页码器派不上用场：paginated 关掉
 * （不送 pageIndex/pageSize），游标状态（页号、每页起点、下一页游标）由
 * api 闭包自己持有——筛选条件（label/model/范围/每页条数）一变，闭包识别
 * 出是新的查询就回到第一页；只有翻页按钮在条件不变的前提下推进游标。
 */
const props = defineProps<{ portal?: boolean }>()

/** portal 模式走 /nasub/portal/…：服务端把可见集写死为调用者的家族。 */
const listLogs = props.portal ? listOwnRequestLogs : listRequestLogs
const { t } = useI18n()

const day = 86400

// 保留期、单次查询的上限、日期选择器能选到的最早日期，是同一个数（天）：
// 后端拒绝更宽的范围，页面上干脆不给选。
const KEEP_DAYS = 15

const nowSec = () => Math.floor(Date.now() / 1000)

// 时间范围（unix 秒，左闭右开）：默认就是整段保留期
const range = ref<[number, number]>([nowSec() - KEEP_DAYS * day, nowSec()])

// 保留期之前的日期没有数据，选了也是空；选得到的范围因此不会超过上限
const disabledDate = (d: Date) => d.getTime() < (nowSec() - KEEP_DAYS * day) * 1000 || d.getTime() > Date.now()

const num = (v: unknown) => Number(v ?? 0).toLocaleString()
const money = (v: unknown) => Number(v ?? 0).toFixed(5)
// 逐请求行：时间到秒——同一分钟内多条请求此前无法分辨（审计页同款 fmtSecond）。
const fmtTime = (sec?: number) => (sec ? fmtSecond(sec * 1000) : '—')

// ---- 游标状态（api 闭包持有；useTable 只管 loading/rows/并发去序） ----
const pageSize = ref(20)
const page = ref(1)
const next = ref<RequestLogCursor | null>(null)
/** 每一页的起点游标：第 1 页没有（从最新一条起），第 n 页 = 第 n−1 页的 next。 */
let cursors: (RequestLogCursor | null)[] = [null]
/** 上一次请求的查询指纹：条件变了就是新查询，回第一页。 */
let lastKey = ''

const table = useTable<RequestLogRow, { label?: string; model?: string }>({
  paginated: false,
  api: async q => {
    const key = `${q.label || ''}|${q.model || ''}|${range.value[0]}|${range.value[1]}|${pageSize.value}`
    if (key !== lastKey) {
      lastKey = key
      cursors = [null]
      page.value = 1
    }
    const cursor = cursors[page.value - 1] ?? null
    const res = await listLogs({
      start: range.value[0], end: range.value[1],
      label: (q.label || '').trim() || undefined,
      model: (q.model || '').trim() || undefined,
      cursor_at: cursor?.created_at,
      cursor_log_id: cursor?.log_id,
      cursor_pool_id: cursor?.pool_id,
      limit: pageSize.value
    })
    next.value = res.data?.next ?? null
    // useTable 的非分页形态读数组：把 {list, next} 折成它要的行集合，
    // next 留在本面板供「下一页」按钮用。
    return { ...res, data: res.data?.list ?? [] }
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
