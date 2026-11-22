<template>
  <el-dialog
    :model-value="visible"
    :title="logsTitle"
    width="940px"
    @update:model-value="emit('update:visible', $event)"
    @open="onOpen"
  >
    <!-- The logs page's filters cut to what one channel needs: the time range. -->
    <div class="logs-toolbar">
      <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" />
      <el-button type="primary" :loading="loading" @click="search">
        {{ $t('common.search') }}
      </el-button>
      <!-- Exports the whole range, not just this page: the same authenticated
           download the logs page uses, pinned to this channel. -->
      <el-button :loading="exporting" class="logs-export" @click="handleExport">
        {{ $t('nasub.logs.export') }}
      </el-button>
    </div>

    <el-table v-loading="loading" :data="rows" row-key="id" size="small">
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
      <el-table-column :label="$t('nasub.logs.model')" prop="model_name" min-width="150" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.logs.stream')" min-width="85">
        <template #default="{ row }">
          <div class="lg-stack">
            <span :class="row.is_stream ? 'lg-stream' : 'lg-muted'">
              {{ row.is_stream ? $t('nasub.logs.stream') : $t('nasub.logs.nonStream') }}
            </span>
            <span v-if="streamSpeed(row) !== null" class="lg-muted">{{ streamSpeed(row) }} t/s</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.logs.tokens')" min-width="125">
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
      <el-table-column :label="$t('nasub.logs.quota')" min-width="85">
        <template #default="{ row }">
          <span class="lg-mono">{{ fmtUsd(row.quota_usd) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.logs.useTime')" min-width="105">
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
      <el-table-column :label="$t('nasub.logs.requestId')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">
          <span v-if="row.request_id" class="lg-mono">{{ row.request_id }}</span>
          <span v-else>—</span>
        </template>
      </el-table-column>
    </el-table>

    <Pagination
      v-show="total > 0"
      :total="total"
      :page="page"
      :limit="pageSize"
      @pagination="onPage"
    />
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import Pagination from '@/components/Pagination/index.vue'
import { downloadLogs, listLogs, type LogRow } from '@/api/nasub'
import {
  fmtLogTime, logTypeMeta, streamSpeed, cacheTokens, frtSec, frtTone, durTone, fmtUseTime, fmtUsd
} from './logs-format'

/**
 * The channel page's 查看日志 dialog: the logs page reduced to one channel --
 * the time-range filter, the usage columns and the pager. The channel id is
 * fixed by whoever opened the dialog; the data scope stays the backend's.
 * Cells follow the logs page's new-api-style rendering via logs-format.ts.
 */
const props = defineProps<{ visible: boolean; channel: { id: number; label?: string; name?: string } | null }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()

const { t } = useI18n()

const day = 86400

const range = ref<[string, string]>(['0', '0'])
const rows = ref<LogRow[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(50)
const loading = ref(false)

const logsTitle = computed(() => {
  const c = props.channel
  const who = c ? `#${c.id} ${c.label || c.name || ''}`.trim() : ''
  return who ? `${t('nasub.channels.logsTitle')} · ${who}` : t('nasub.channels.logsTitle')
})

const onOpen = () => {
  range.value = [String(Math.floor(Date.now() / 1000 - 7 * day)), String(Math.floor(Date.now() / 1000))]
  page.value = 1
  void load()
}

const search = () => {
  page.value = 1
  void load()
}

const onPage = ({ page: p, limit }: { page: number; limit: number }) => {
  page.value = p
  pageSize.value = limit
  void load()
}

const load = async() => {
  if (!props.channel || loading.value) return
  loading.value = true
  try {
    const res = await listLogs({
      start: range.value[0], end: range.value[1],
      channel_id: props.channel.id,
      p: page.value, page_size: pageSize.value
    })
    const data = res.data as unknown as { logs?: LogRow[]; total?: number }
    rows.value = data.logs ?? []
    total.value = data.total ?? 0
  } catch {
    // reported by the interceptor; show the empty table
    rows.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

/** CSV of the whole filtered range for this channel -- the logs page's
 *  authenticated download, pinned to one channel id. */
const exporting = ref(false)
const handleExport = async() => {
  if (!props.channel || exporting.value) return
  exporting.value = true
  try {
    const blob = await downloadLogs({
      start: range.value[0], end: range.value[1],
      channel_id: props.channel.id
    })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `channel-${props.channel.id}-logs-${Math.floor(Date.now() / 1000)}.csv`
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
.logs-toolbar {
  display: flex;
  gap: 12px;
  align-items: center;
  margin-bottom: 12px;

  .logs-export { margin-left: auto; }
}

// The two-line cell of the logs page, sized down to the dialog's small table.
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

.lg-stream { color: var(--el-color-primary); font-size: 12px; }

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
