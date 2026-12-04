<template>
  <div class="request-logs-panel">
    <!-- 主表视图：一行 = 一个上传批次在时间范围内的消费汇总（请求数 / Tokens /
         额度 / 耗时），只列有请求的批次，消耗多的在前；点批次在弹窗里看逐条
         明细（子表）。筛选走 ProTable 的 search 槽，合计在 footer 槽。 -->
    <ProTable :table="table">
      <template #search>
        <!-- 时间范围必填：明细表按天分区，范围是分区裁剪的前提；单次最多 15 天
             （按模型时主表改读明细，上限不变）——超了就按终点收窄并提示 -->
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
        <el-form-item v-if="!portal" :label="$t('nasub.channels.owner')">
          <el-select
            v-model="table.query.user_id"
            class="owner-select"
            filterable
            clearable
            :placeholder="$t('nasub.requestLogs.ownerPh')"
            @change="table.search()"
          >
            <el-option v-for="s in suppliers" :key="s.userId" :label="ownerLabel(s)" :value="s.userId" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.requestLogs.batch')">
          <el-input
            v-model="table.query.label"
            clearable
            :placeholder="$t('nasub.requestLogs.labelPh')"
            @keyup.enter="table.search()"
            @clear="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colType')">
          <el-select v-model="table.query.type" clearable :placeholder="$t('nasub.portal.filterType')" @change="table.search()">
            <el-option v-for="tp in typeOptions" :key="tp.value" :label="tp.label" :value="tp.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colStatus')">
          <el-select v-model="table.query.status" class="status-select" @change="table.search()">
            <el-option :label="$t('nasub.channels.enabled')" :value="1" />
            <el-option :label="$t('nasub.channels.disabled')" :value="2" />
            <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colModels')">
          <el-input
            v-model="table.query.model"
            clearable
            :placeholder="$t('nasub.requestLogs.modelPh')"
            @keyup.enter="onModelSearch"
            @clear="onModelSearch"
          />
        </el-form-item>
      </template>

      <template #toolbar>
        <span class="range-hint">{{ $t('nasub.requestLogs.rangeHint') }}</span>
      </template>

      <el-table-column :label="$t('nasub.requestLogs.batch')" min-width="220">
        <template #default="{ row }">
          <el-link type="primary" underline="never" @click="openDetail(row)">
            {{ firstName(row) }}<span v-if="(row.names || []).length > 1" class="more-count">
              {{ $t('nasub.supplies.andMore', { n: (row.names || []).length - 1 }) }}
            </span>
          </el-link>
          <div class="sub-line">{{ row.label }} · #{{ row.supply_id }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colType')" min-width="110">
        <template #default="{ row }">
          <el-tag type="info" size="small" disable-transitions>{{ typeName(row.type) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colStatus')" min-width="90">
        <template #default="{ row }">
          <StatusTag
            :label-key="row.status === 1 ? 'nasub.channels.enabled' : 'nasub.channels.disabled'"
            :tag="row.status === 1 ? 'success' : 'info'"
          />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.owner')" min-width="120" show-overflow-tooltip>
        <template #default="{ row }">{{ row.owner_name || ('#' + row.owner_user_id) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.requests')" min-width="100" align="right">
        <template #default="{ row }">{{ num(row.requests) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.channelsUsed')" min-width="110" align="right">
        <template #default="{ row }">{{ num(row.channels) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.promptTokens')" min-width="120" align="right">
        <template #default="{ row }">{{ num(row.prompt_tokens) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.completionTokens')" min-width="120" align="right">
        <template #default="{ row }">{{ num(row.completion_tokens) }}</template>
      </el-table-column>
      <!-- 额度 5 位小数，与渠道消耗列同口径 -->
      <el-table-column :label="$t('nasub.requestLogs.used')" min-width="125" align="right">
        <template #default="{ row }">${{ money(row.used) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.avgUseTime')" min-width="110" align="right">
        <template #default="{ row }">{{ Number(row.avg_use_time ?? 0).toFixed(2) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.firstAt')" min-width="165">
        <template #default="{ row }">{{ fmtTime(row.first_at) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.lastAt')" min-width="165">
        <template #default="{ row }">{{ fmtTime(row.last_at) }}</template>
      </el-table-column>
      <template #empty>
        <el-empty :description="$t('nasub.requestLogs.empty')" />
      </template>

      <!-- 页脚：筛选结果的合计（不是本页）；按模型汇总时另挂一个标记 -->
      <template #footer>
        <div v-if="summary" class="sum-line">
          <span>{{ $t('nasub.requestLogs.summary', {
            supplies: num(summary.supplies), requests: num(summary.requests),
            prompt: num(summary.prompt_tokens), completion: num(summary.completion_tokens),
            used: money(summary.used)
          }) }}</span>
          <el-tag v-if="byModel" size="small" type="info" disable-transitions>
            {{ $t('nasub.requestLogs.byModel', { model: byModel }) }}
          </el-tag>
        </div>
      </template>
    </ProTable>

    <!-- 明细弹窗（子表）：按列表实际生效的时间范围与模型取该批次的逐条消费日志 -->
    <RequestLogDetailDialog
      v-model:visible="detail.visible"
      :supply="detail.supply"
      :start="applied.start"
      :end="applied.end"
      :model="applied.model"
      :portal="portal"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import StatusTag from '@/components/nasub/StatusTag.vue'
import RequestLogDetailDialog from '@/components/nasub/RequestLogDetailDialog.vue'
import { useTable } from '@/composables'
import { channelTypeOf, CHANNEL_TYPE_CATALOG } from '@/constants/nasubChannelTypes'
import {
  listRequestLogSupplies, listOwnRequestLogSupplies, listSuppliers,
  type RequestLogSupplyRow, type RequestLogTotals, type SupplierView
} from '@/api/nasub'

/**
 * 「请求日志」页的主表视图：一行 = 一个上传批次在时间范围内的消费汇总，
 * 点批次在弹窗里看该批次的逐条明细。数据是 worker 从站点日志导出流抄进
 * 应用库的有归属的消费日志，只保留 15 天；查询按「人 → 主表（批次）→
 * 明细」三层。portal = 供应商工作台入口：读自己的（服务端写死归属=调用
 * 者），没有归属人筛选，走 portal 端点。
 */
const props = defineProps<{ portal?: boolean }>()

/** portal 模式走 /nasub/portal/…：服务端把归属写死为调用者本人。 */
const listSupplies = props.portal ? listOwnRequestLogSupplies : listRequestLogSupplies
const { t } = useI18n()

interface RequestLogQuery {
  user_id?: number
  label?: string
  type?: number
  status?: number
  model?: string
}

const day = 86400

// 保留期、单次查询的上限、日期选择器能选到的最早日期，是同一个数（天）：
// 后端拒绝更宽的范围（按模型时也一样），页面上干脆不给选。
const KEEP_DAYS = 15

const nowSec = () => Math.floor(Date.now() / 1000)

// 时间范围（unix 秒，左闭右开）：默认就是整段保留期；范围不进 table.query——
// 它不是 ProTable 筛选表单的字段，翻页/重置都不该动它
const range = ref<[number, number]>([nowSec() - KEEP_DAYS * day, nowSec()])

// 保留期之前的日期没有数据，选了也是空；选得到的范围因此不会超过上限
const disabledDate = (d: Date) => d.getTime() < (nowSec() - KEEP_DAYS * day) * 1000 || d.getTime() > Date.now()

const typeName = (id: number) => channelTypeOf(id).name
const num = (v: unknown) => Number(v ?? 0).toLocaleString()
const money = (v: unknown) => Number(v ?? 0).toFixed(5)
const fmtTime = (sec?: number) => (sec ? new Date(sec * 1000).toLocaleString() : '—')

/** 批次列：子表渠道的推送名（多条取第一条 + 「等 N 条」）。 */
const firstName = (row: RequestLogSupplyRow) => (row.names || [])[0] || row.label

// 分类筛选项：全量类型目录（提交时记录的类型号都在其中）
const typeOptions = CHANNEL_TYPE_CATALOG.map(ct => ({ value: ct.id, label: ct.name }))

// 归属人下拉（按人）：与渠道页同一份账号表；总代的 id 由后端展开成整个家族。
// portal 模式没有这一筛选（只见自己的），账号表也不拉。
const suppliers = ref<SupplierView[]>([])
const ownerLabel = (s: SupplierView) => (s.nickName ? `${s.username} (${s.nickName})` : s.username)
onMounted(async() => {
  if (props.portal) return
  try {
    const res = await listSuppliers({ pageIndex: 1, pageSize: 100 })
    suppliers.value = res.data?.list ?? []
  } catch {
    // 拦截器已提示；下拉留空退化为不可筛，不影响列表
  }
})

// ---- 合计与生效条件：弹窗要按「列表实际用过的」时间范围与模型取明细 ----
const summary = ref<RequestLogTotals | null>(null)
const byModel = ref('')
const applied = reactive<{ start: number; end: number; model: string }>({
  start: range.value[0], end: range.value[1], model: ''
})

const table = useTable<RequestLogSupplyRow, RequestLogQuery>({
  api: async q => {
    const [start, end] = range.value
    const model = q.model?.trim() || ''
    const res = await listSupplies({
      start, end,
      user_id: q.user_id || undefined,
      label: q.label || undefined,
      type: q.type || undefined,
      status: q.status || undefined,
      model: model || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    summary.value = res.data?.total ?? null
    byModel.value = res.data?.by_model ? model : ''
    applied.start = start
    applied.end = end
    applied.model = model
    return res
  },
  idKey: 'supply_id',
  defaultQuery: () => ({ user_id: undefined, label: undefined, type: undefined, status: 0, model: undefined }),
  onError: () => {
    // 行已清空，合计不能留着上一次筛选的数字
    summary.value = null
    byModel.value = ''
  }
})

/** 把范围收窄到上限内（以终点为准）并提示；返回是否动过。 */
const clampRange = () => {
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

function onModelSearch() {
  void table.search()
}

// ---- 明细弹窗 ----
const detail = reactive<{ visible: boolean; supply: RequestLogSupplyRow | null }>({ visible: false, supply: null })

function openDetail(row: RequestLogSupplyRow) {
  detail.supply = row
  detail.visible = true
}
</script>

<style lang="scss" scoped>
.sub-line,
.more-count {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.sub-line { margin-top: 2px; }

.more-count { margin-left: 4px; }

.owner-select { width: 200px; }
.status-select { width: 130px; }

.range-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

// 页脚合计：一行小字贴在分页下面，不抢表格的视觉重量
.sum-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 8px 2px 0;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
</style>
