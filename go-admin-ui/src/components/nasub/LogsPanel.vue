<template>
  <div class="logs-panel">
    <el-alert
      v-if="degraded.length"
      type="warning"
      :closable="false"
      class="logs-degraded"
      :title="$t('nasub.logs.degraded') + ': ' + degradedNames"
    />

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.logs.time')" class="is-wide">
              <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" />
            </el-form-item>
            <!-- Pool: the query runs over that pool alone (backend pool_id). -->
            <el-form-item :label="$t('nasub.logs.pool')">
              <el-select v-model="table.query.poolId" clearable filterable @change="onNarrowChange">
                <el-option
                  v-for="p in poolOptions"
                  :key="p.id"
                  :value="p.id"
                  :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`"
                />
              </el-select>
            </el-form-item>
            <!-- Channel: remote search by pushed name, narrowed by the pool and
                 the owner picked above; sends the local channel id. -->
            <el-form-item :label="$t('nasub.logs.channel')">
              <el-select
                v-model="table.query.channelId"
                clearable
                filterable
                remote
                :remote-method="searchChannels"
                :loading="channelsLoading"
                :placeholder="$t('nasub.logs.channelPick')"
              >
                <el-option
                  v-for="c in channelOptions"
                  :key="c.id"
                  :value="c.id"
                  :label="`#${c.id} ${c.label || c.name}`"
                />
              </el-select>
            </el-form-item>
            <!-- Owner (attribution): backend-side only, same source as the
                 channels page's owner column. -->
            <el-form-item v-if="admin" :label="$t('nasub.logs.owner')">
              <el-select v-model="table.query.userId" clearable filterable @change="onNarrowChange">
                <el-option
                  v-for="s in suppliers"
                  :key="s.userId"
                  :value="s.userId"
                  :label="s.username"
                />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button :loading="exporting" @click="handleExport">{{ $t('nasub.logs.export') }}</el-button>
          </template>

          <!-- Column set follows new-api's log table: the value and its muted
               sub-line share a cell. -->
          <el-table-column :label="$t('nasub.logs.time')" min-width="150">
            <template #default="{ row }">
              <div class="lg-stack">
                <span class="lg-mono">{{ fmtLogTime(row.created_at) }}</span>
                <el-tag v-if="logTypeMeta(row.type)" :type="logTypeMeta(row.type)!.tag" size="small" effect="light">
                  {{ $t('nasub.logs.' + logTypeMeta(row.type)!.key) }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.logs.pool')" prop="pool_name" min-width="100" />
          <el-table-column :label="$t('nasub.logs.channel')" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="lg-clip">{{ channelName(row) || '—' }}</span>
            </template>
          </el-table-column>
          <!-- Owner comes from the owners side map (admins only). -->
          <el-table-column v-if="admin" :label="$t('nasub.logs.owner')" min-width="110">
            <template #default="{ row }">{{ owners[String(row.channel_id)] || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.logs.model')" prop="model_name" min-width="150" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.logs.stream')" min-width="90">
            <template #default="{ row }">
              <div class="lg-stack">
                <span :class="row.is_stream ? 'lg-stream' : 'lg-muted'">
                  {{ row.is_stream ? $t('nasub.logs.stream') : $t('nasub.logs.nonStream') }}
                </span>
                <span v-if="streamSpeed(row) !== null" class="lg-muted">{{ streamSpeed(row) }} t/s</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.logs.tokens')" min-width="130">
            <template #default="{ row }">
              <div class="lg-stack">
                <span class="lg-mono">
                  {{ (row.prompt_tokens || 0).toLocaleString() }} / {{ (row.completion_tokens || 0).toLocaleString() }}
                </span>
                <span v-if="cacheTokens(row) !== null" class="lg-muted">{{ $t('nasub.logs.cache') }}↓ {{ cacheTokens(row)!.toLocaleString() }}</span>
              </div>
            </template>
          </el-table-column>
          <!-- 费用 in dollars, divided by the backend at the home pool's unit. -->
          <el-table-column :label="$t('nasub.logs.quota')" min-width="90">
            <template #default="{ row }">
              <span class="lg-mono">{{ fmtUsd(row.quota_usd) }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.logs.useTime')" min-width="110">
            <template #default="{ row }">
              <div class="lg-timing">
                <div v-if="frtSec(row) !== null" class="lg-line" :class="frtTone(frtSec(row)!)">
                  <span class="lg-k">{{ $t('nasub.logs.firstToken') }}</span>
                  <span class="lg-v">{{ frtSec(row)!.toFixed(1) }}s</span>
                </div>
                <div class="lg-line" :class="durTone(row)">
                  <span class="lg-k">{{ $t('nasub.logs.duration') }}</span>
                  <span class="lg-v">{{ fmtUseTime(row.use_time) }}</span>
                </div>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.logs.requestId')" min-width="180" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.request_id" class="lg-mono">{{ row.request_id }}</span>
              <span v-else>—</span>
            </template>
          </el-table-column>
        </ProTable>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listLogs, listSuppliers, listChannels, listPoolNames, downloadLogs,
  type LogsPage, type LogRow, type SupplierView, type ChannelItem
} from '@/api/nasub'
import {
  fmtLogTime, logTypeMeta, streamSpeed, cacheTokens, frtSec, durTone, frtTone, fmtUseTime, fmtUsd
} from './logs-format'

/**
 * The shared logs panel both the backend page and the workspace page render
 * (design §5.2). Filters: time range, pool, channel and owner (admin only) --
 * each row is tied to its pool and its channel. The data scope itself stays
 * the backend's call (a supplier sees only their own channels). Columns follow
 * new-api's log table; the cell helpers live in logs-format.ts.
 */
const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const day = 86400
const range = ref<[string, string]>([String(Math.floor(Date.now() / 1000 - 7 * day)), String(Math.floor(Date.now() / 1000))])

const total = ref(0)
const degraded = ref<{ pool_id: number; name?: string; reason: string }[]>([])
const channelNames = ref<Record<string, string>>({})
const owners = ref<Record<string, string>>({})

// ── Row helpers ─────────────────────────────────────────────────────
/** 渠道列只显名称（缺省回退 channel_names 映射）。 */
const channelName = (row: LogRow) =>
  row.channel_name || channelNames.value[String(row.channel_id)] || ''

// ── The list（服务端分页：p / page_size） ─────────────────────────────
const table = useTable<LogRow, {
  poolId?: number; channelId?: number; userId?: number
}>({
  api: async q => {
    const res = await listLogs({
      start: range.value[0], end: range.value[1],
      pool_id: q.poolId || undefined,
      channel_id: q.channelId || undefined,
      user_id: props.admin && q.userId ? q.userId : undefined,
      p: q.pageIndex, page_size: q.pageSize
    })
    const data = res.data as unknown as LogsPage
    total.value = data.total ?? 0
    degraded.value = data.notices?.degraded ?? []
    channelNames.value = data.channel_names ?? {}
    owners.value = data.owners ?? {}
    return { code: 200, msg: 'ok', data: { list: data.logs ?? [], count: data.total ?? 0, pageIndex: q.pageIndex, pageSize: q.pageSize }}
  },
  idKey: 'id',
  pageSize: 50,
  defaultQuery: () => ({ poolId: undefined, channelId: undefined, userId: undefined })
})

// ── 号池 / 渠道 / 归属下拉（渠道随号池与归属收窄） ─────────────────────
const poolOptions = ref<{ id: number; name: string; accept_new: boolean }[]>([])
const suppliers = ref<SupplierView[]>([])
const channelOptions = ref<ChannelItem[]>([])
const channelsLoading = ref(false)

const searchChannels = async(kw: string) => {
  channelsLoading.value = true
  try {
    const res = await listChannels({
      name: kw || undefined,
      pool_id: table.query.poolId || undefined,
      user_id: props.admin && table.query.userId ? table.query.userId : undefined,
      pageIndex: 1, pageSize: 50
    })
    channelOptions.value = res.data?.list ?? []
  } catch {
    // already reported by the interceptor; just drop the stale options
    channelOptions.value = []
  } finally {
    channelsLoading.value = false
  }
}

/** Pool or owner changed: the picked channel is probably out of the new
 *  scope, so clear it and reload the options under the new narrowing. */
const onNarrowChange = () => {
  table.query.channelId = undefined
  void searchChannels('')
}

onMounted(async() => {
  const asks: Promise<unknown>[] = [listPoolNames(), searchChannels('')]
  if (props.admin) asks.push(listSuppliers())
  try {
    const [poolsRes, suppliersRes] = await Promise.all(asks)
    poolOptions.value = (poolsRes as unknown as { data: typeof poolOptions.value }).data ?? []
    // the supplier list is paged: the filter takes its rows, whole range in one
    // page is plenty for a dropdown
    if (suppliersRes) {
      suppliers.value = (suppliersRes as unknown as { data: { list?: SupplierView[] }}).data?.list ?? []
    }
  } catch {
    // reported by the interceptor; the filters just stay empty
  }
})

/** 降级号池的名字列表（reason 对号商是固定文案，不展示）。 */
const degradedNames = computed(() =>
  degraded.value.map(d => d.name || `#${d.pool_id}`).join(', '))

/** Export with the session's Authorization header -- the route is
 *  authenticated, and window.open could not carry it (401 envelope). */
const exporting = ref(false)
const handleExport = async() => {
  if (exporting.value) return
  exporting.value = true
  try {
    const q: Record<string, unknown> = { start: range.value[0], end: range.value[1] }
    if (table.query.poolId) q.pool_id = table.query.poolId
    if (table.query.channelId) q.channel_id = table.query.channelId
    if (props.admin && table.query.userId) q.user_id = table.query.userId
    const blob = await downloadLogs(q)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `logs-${Math.floor(Date.now() / 1000)}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch(e) {
    // no shared interceptor on this path, so the message is ours to show
    ElMessage.error(e instanceof Error && e.message ? e.message : String(e))
  } finally {
    exporting.value = false
  }
}
</script>

<style lang="scss" scoped>
.logs-degraded { margin-bottom: 12px; }

// The two-line cell: value over its muted sub-line, like new-api's log table.
.lg-stack {
  display: flex;
  flex-direction: column;
  gap: 2px;
  line-height: 1.4;
}

.lg-mono {
  font-family: 'JetBrains Mono', 'Menlo', 'Consolas', monospace;
  font-size: 12px;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.lg-muted {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.lg-clip {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lg-stream { color: var(--el-color-primary); font-size: 13px; }

// Timing: label over value with a tone bar, keyed to new-api's thresholds.
.lg-timing {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 12px;
}

.lg-line {
  display: flex;
  align-items: center;
  gap: 6px;
  padding-left: 6px;
  border-left: 3px solid var(--el-color-success);

  .lg-k { color: var(--el-text-color-secondary); }

  .lg-v {
    font-variant-numeric: tabular-nums;
    font-weight: 500;
  }

  &.lg-ok { border-left-color: var(--el-color-success); }
  &.lg-warn { border-left-color: var(--el-color-warning); }
  &.lg-bad { border-left-color: var(--el-color-danger); }
}
</style>
