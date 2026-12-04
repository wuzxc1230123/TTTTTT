<template>
  <el-dialog
    v-model="visible"
    :title="supply ? `${$t('nasub.requestLogs.detailTitle')} · ${supply.label}` : $t('nasub.requestLogs.detailTitle')"
    width="1100px"
    destroy-on-close
    class="request-log-detail-dialog"
  >
    <!-- 主表摘要条：这一个批次在所查时间范围内的数字（主表行原样带过来） -->
    <div v-if="supply" class="sum-line">
      <span class="sum-item">{{ $t('nasub.requestLogs.batch') }}: <b>{{ supply.label }}</b> #{{ supply.supply_id }}</span>
      <span class="sum-item">{{ $t('nasub.channels.owner') }}: <b>{{ supply.owner_name || ('#' + supply.owner_user_id) }}</b></span>
      <span class="sum-item">{{ $t('nasub.requestLogs.time') }}: <b>{{ fmtTime(start) }} ~ {{ fmtTime(end) }}</b></span>
      <span class="sum-item">{{ $t('nasub.requestLogs.requests') }}: <b>{{ num(supply.requests) }}</b></span>
      <span class="sum-item">{{ $t('nasub.requestLogs.used') }}: <b>${{ money(supply.used) }}</b></span>
    </div>

    <!-- 明细筛选：模型 / 渠道；改了回到第一页。portal 模式没有渠道列表
         接口（后台专用），只留模型筛选 -->
    <div class="filters">
      <el-input
        v-model="filters.model"
        class="model-input"
        clearable
        :placeholder="$t('nasub.requestLogs.modelPh')"
        @keyup.enter="reload"
        @clear="reload"
      />
      <el-select
        v-if="!portal"
        v-model="filters.channelId"
        class="channel-select"
        filterable
        clearable
        :placeholder="$t('nasub.requestLogs.allChannels')"
        @change="reload"
      >
        <el-option v-for="c in channels" :key="c.id" :label="c.name" :value="c.id" />
      </el-select>
      <span class="muted hint">{{ $t('nasub.requestLogs.pagerHint') }}</span>
    </div>

    <!-- 子表：一条有归属的消费日志一行，时间倒序 -->
    <el-table v-loading="loading" :data="rows" :row-key="rowKey" size="small">
      <el-table-column :label="$t('nasub.requestLogs.time')" min-width="165">
        <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.type')" width="90">
        <template #default="{ row }">
          <el-tag :type="row.type === 2 ? 'success' : 'info'" size="small" disable-transitions>
            {{ $t('nasub.requestLogs.consume') }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colModels')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">{{ row.model_name || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.promptTokens')" min-width="110" align="right">
        <template #default="{ row }">{{ num(row.prompt_tokens) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.completionTokens')" min-width="110" align="right">
        <template #default="{ row }">{{ num(row.completion_tokens) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.used')" min-width="120" align="right">
        <template #default="{ row }">${{ money(row.used) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.useTime')" min-width="90" align="right">
        <template #default="{ row }">{{ row.use_time }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.requestLogs.channel')" min-width="220" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.channel_name || ('#' + row.channel_id) }}</div>
          <div class="sub-line">{{ $t('nasub.requestLogs.logId') }} {{ row.log_id }} · {{ $t('nasub.channels.pool') }} {{ poolLabel(row.pool_id) }}</div>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty :description="$t('nasub.requestLogs.empty')" />
      </template>
    </el-table>

    <!-- 续页：游标翻页。数一个月的行数正是日志表不该跑的查询，所以没有总数，
         只有「上一页 / 下一页」和页码 -->
    <div class="pager">
      <span class="muted">
        {{ $t('nasub.requestLogs.page', { n: page }) }}<template v-if="rows.length"> · {{ $t('nasub.requestLogs.rowsOnPage', { n: rows.length }) }}</template>
      </span>
      <div class="pager-actions">
        <span class="muted">{{ $t('nasub.requestLogs.pageSize') }}</span>
        <el-select v-model="pageSize" class="size-select" @change="reload">
          <el-option v-for="n in [20, 50, 100, 200]" :key="n" :label="n" :value="n" />
        </el-select>
        <el-button :disabled="page <= 1 || loading" @click="go(-1)">{{ $t('nasub.requestLogs.prev') }}</el-button>
        <el-button :disabled="!next || loading" @click="go(1)">{{ $t('nasub.requestLogs.next') }}</el-button>
      </div>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'

import {
  listRequestLogs, listOwnRequestLogs, listChannels, listPools,
  type RequestLogSupplyRow, type RequestLogRow, type RequestLogCursor, type ChannelItem
} from '@/api/nasub'

/**
 * 请求日志明细弹窗（「请求日志」主表页的子表视图）：一个批次在主表实际
 * 生效的时间范围内、按模型 / 渠道收窄后的逐条消费日志——时间、类型、模型、
 * Tokens（入 / 出）、额度、耗时。服务端游标翻页：next 为下一页的起点，
 * 没有总数；每次开窗从主表的模型筛选带过来，回到第一页。
 */
const props = withDefaults(defineProps<{
  visible: boolean
  supply: RequestLogSupplyRow | null
  /** 主表实际查询用的时间范围（unix 秒，左闭右开）。 */
  start: number
  end: number
  /** 主表正在按这个模型汇总；明细跟着收窄，可在此清掉。 */
  model?: string
  /** portal = 供应商工作台入口：读自己的明细（服务端写死归属），无渠道筛选。 */
  portal?: boolean
}>(), {
  model: '',
  portal: false
})
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
  if (v) open()
})

const num = (v: unknown) => Number(v ?? 0).toLocaleString()
const money = (v: unknown) => Number(v ?? 0).toFixed(5)
const fmtTime = (sec?: number) => (sec ? new Date(sec * 1000).toLocaleString() : '—')
const rowKey = (r: RequestLogRow) => `${r.pool_id}:${r.log_id}:${r.created_at}`

// ---- 明细筛选 ----
const filters = reactive<{ model: string; channelId?: number }>({ model: '', channelId: undefined })
const channels = ref<ChannelItem[]>([])

// ---- 站点名 ----
// 副行原来只给得出「站点 #id」；开窗时拉一次站点列表把 id 换成名称。
// 拉不到或站点已删（映射里没有）退回 #id，不影响列表本身。
const poolNames = ref<Record<number, string>>({})
async function loadPoolNames() {
  try {
    const res = await listPools({ pageIndex: 1, pageSize: 100 })
    const names: Record<number, string> = {}
    for (const p of res.data?.list ?? []) names[p.id] = p.name
    poolNames.value = names
  } catch { /* 拦截器已报错；副行退回 #id */ }
}
const poolLabel = (poolId: number) => poolNames.value[poolId] ?? `#${poolId}`

// 渠道下拉：该批次的渠道（批次下有多个渠道时按渠道收窄）。portal 模式
// 不拉（列表接口是后台专用，供应商调用会被拒），筛选随模板隐藏。
async function loadChannels() {
  if (!props.supply || props.portal) return
  try {
    const res = await listChannels({ supply_id: props.supply.supply_id, pageIndex: 1, pageSize: 100 })
    channels.value = res.data?.list ?? []
  } catch { /* 拦截器已报错；下拉留空，筛选退化为不可用 */ }
}

// ---- 明细（游标翻页） ----
const rows = ref<RequestLogRow[]>([])
const loading = ref(false)
const next = ref<RequestLogCursor | null>(null)
const pageSize = ref(20)
const page = ref(1)
/** 每一页的起点游标：第 1 页没有（从最新一条起），第 n 页 = 第 n−1 页的 next。 */
let cursors: (RequestLogCursor | null)[] = [null]
/** 最近一次请求的序号：慢请求晚到不能盖掉后发的那次。 */
let token = 0

async function load() {
  if (!props.supply) return
  const mine = ++token
  const cursor = cursors[page.value - 1] ?? null
  loading.value = true
  try {
    const listLogs = props.portal ? listOwnRequestLogs : listRequestLogs
    const res = await listLogs({
      supply_id: props.supply.supply_id,
      start: props.start,
      end: props.end,
      model: filters.model.trim() || undefined,
      channel_id: filters.channelId || undefined,
      cursor_at: cursor?.created_at,
      cursor_log_id: cursor?.log_id,
      cursor_pool_id: cursor?.pool_id,
      limit: pageSize.value
    })
    if (mine !== token) return
    rows.value = res.data?.list ?? []
    next.value = res.data?.next ?? null
  } catch {
    if (mine !== token) return
    // 拦截器已报错：本页清空、游标不动，翻回去还能重来
    rows.value = []
    next.value = null
  } finally {
    if (mine === token) loading.value = false
  }
}

/** 回到第一页重读（筛选变了、每页条数变了）。 */
function reload() {
  page.value = 1
  cursors = [null]
  void load()
}

function go(dir: 1 | -1) {
  if (dir === 1) {
    if (!next.value) return
    cursors[page.value] = next.value
    page.value++
  } else {
    if (page.value <= 1) return
    page.value--
  }
  void load()
}

function open() {
  filters.model = props.model || ''
  filters.channelId = undefined
  channels.value = []
  void loadPoolNames()
  void loadChannels()
  reload()
}
</script>

<style lang="scss" scoped>
.sum-line {
  display: flex;
  flex-wrap: wrap;
  gap: 18px;
  margin-bottom: 12px;
  padding: 10px 14px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
  font-size: 13px;
  color: var(--el-text-color-secondary);

  b {
    color: var(--el-text-color-primary);
    font-weight: 600;
    margin-left: 4px;
  }
}

.filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.model-input { width: 220px; }
.channel-select { width: 220px; }
.size-select { width: 90px; }

.hint {
  font-size: 12px;
  margin-left: auto;
}

.muted { color: var(--el-text-color-secondary); }

.sub-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 12px;
  font-size: 13px;
}

.pager-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
