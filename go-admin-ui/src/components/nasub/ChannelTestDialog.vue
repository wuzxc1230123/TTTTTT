<template>
  <el-dialog
    :model-value="visible"
    width="920px"
    top="8vh"
    @update:model-value="emit('update:visible', $event)"
    @open="reset"
    @close="onClosed"
  >
    <template #header>
      <span class="test-title">
        {{ $t('nasub.channels.testTitle') }}:
        <span class="test-channel">{{ channel?.name || channel?.label }}</span>
      </span>
    </template>

    <!-- 测试方式：经 New API（真实链路）= 站点测试端点；直接测官方 = 本地
         实现，经渠道出口代理用原始密钥请求官方，验证密钥本身。
         控件包单一根容器（rolldown 吞平铺节点，同 ProviderFields 规避） -->
    <div class="test-controls">
      <el-radio-group v-model="mode" class="test-mode" @change="reset">
        <el-radio-button value="newapi">{{ $t('nasub.channels.testModeNewapi') }}</el-radio-button>
        <el-radio-button value="direct">{{ $t('nasub.channels.testModeDirect') }}</el-radio-button>
      </el-radio-group>
      <el-alert
        v-if="mode === 'direct'"
        type="info"
        :closable="false"
        class="test-mode-note"
      >
        <div class="alert-body">{{ $t('nasub.channels.testDirectNote') }}</div>
      </el-alert>
      <el-input
        v-if="mode === 'direct'"
        v-model="content"
        clearable
        :placeholder="$t('nasub.channels.testDirectContentPh')"
        class="test-content"
      />
    </div>

    <!-- The channel's models: batch test them, or test one on its row.
         Endpoint/stream options stay at new-api's defaults (auto detect,
         non-streaming) -- the controls were hidden as noise here. -->
    <div class="test-models-head">
      <div>
        <p class="test-models-title">{{ $t('nasub.channels.testModelsTitle') }}</p>
        <p class="test-hint">{{ $t('nasub.channels.testModelsHint') }}</p>
      </div>
      <el-input
        v-model="searchTerm"
        clearable
        :placeholder="$t('nasub.channels.testFilter')"
        class="test-search"
        @input="page = 1"
      />
    </div>
    <div class="test-actions">
      <template v-if="batchRunning">
        <el-button type="primary" size="small" :disabled="batchStopping" @click="stopBatchRun">
          {{ $t(batchStopping ? 'nasub.channels.testStopping' : 'nasub.channels.testStop') }}
        </el-button>
      </template>
      <el-button
        v-else
        type="primary"
        :disabled="busy || filtered.length === 0"
        @click="runBatch(filtered)"
      >{{ $t(searchTerm ? 'nasub.channels.testMatching' : 'nasub.channels.testAll', { count: filtered.length }) }}</el-button>
    </div>

    <el-table :data="pagedRows" row-key="model" @selection-change="onSelection">
      <el-table-column type="selection" reserve-selection width="42" />
      <el-table-column :label="$t('nasub.channels.models')" prop="model" sortable min-width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <span>{{ row.model }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.status')" width="110">
        <template #default="{ row }">
          <el-tag
            v-if="result(row.model).status === 'success'"
            type="success"
            disable-transitions
          >{{ $t('nasub.channels.testOk') }}</el-tag>
          <el-tag
            v-else-if="result(row.model).status === 'error'"
            type="danger"
            disable-transitions
          >{{ $t('nasub.channels.testFail') }}</el-tag>
          <el-tag
            v-else-if="result(row.model).status === 'testing'"
            disable-transitions
          >{{ $t('nasub.channels.testTesting') }}</el-tag>
          <el-tag v-else type="info" disable-transitions>
            {{ $t('nasub.channels.testNotTested') }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.testResult')" min-width="280">
        <template #default="{ row }">
          <span v-if="result(row.model).status === 'success'" class="test-time">
            <template v-if="mode === 'direct'">
              {{ $t('nasub.channels.testKeysOk', { ok: result(row.model).okKeys, total: result(row.model).totalKeys }) }}
              ·
            </template>
            {{ fmtTime(result(row.model).time) }}
          </span>
          <span v-else-if="result(row.model).status === 'testing'" class="test-muted">
            {{ $t('nasub.channels.testTesting') }}
          </span>
          <span v-else-if="failure(row.model)" class="test-failure">
            {{ failure(row.model)!.summary }}
            <el-button
              v-if="failure(row.model)!.details"
              link
              type="primary"
              size="small"
              @click="details = { model: row.model, ...failure(row.model)! }"
            >{{ $t('nasub.channels.testDetails') }}</el-button>
          </span>
          <span v-else class="test-muted">-</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.testActions')" width="72" align="center">
        <template #default="{ row }">
          <el-button
            link
            :loading="result(row.model).status === 'testing'"
            :disabled="result(row.model).status === 'testing' || batchRunning"
            :title="$t('nasub.channels.test')"
            @click="runOne(row.model)"
          >
            <el-icon v-if="result(row.model).status !== 'testing'"><Odometer /></el-icon>
          </el-button>
        </template>
      </el-table-column>
    </el-table>

    <el-pagination
      v-model:current-page="page"
      v-model:page-size="pageSize"
      :page-sizes="[30, 50, 100]"
      :total="filtered.length"
      layout="total, sizes, prev, pager, next"
      class="test-pager"
    />

    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.close') }}</el-button>
    </template>
  </el-dialog>

  <!-- Failure details: the model, the one-line summary and the whole error. -->
  <el-drawer v-model="detailsOpen" size="480px" :title="$t('nasub.channels.testDetails')">
    <template v-if="details">
      <p class="test-detail-model">{{ details.model }}</p>
      <p class="test-detail-label">{{ $t('nasub.channels.testResult') }}</p>
      <p class="test-detail-text">{{ details.summary }}</p>
      <p class="test-detail-label">{{ $t('nasub.channels.testDetails') }}</p>
      <pre class="test-detail-pre">{{ details.details }}</pre>
      <el-button size="small" @click="copyDetails">
        {{ $t('nasub.channels.testCopy') }}
      </el-button>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Odometer } from '@element-plus/icons-vue'

import { testChannel, testChannelDirect, type ChannelItem, type DirectKeyResult } from '@/api/nasub'

/**
 * The channel test dialog, after new-api's own: test the channel's models one
 * by one or in a batch -- each row shows its own status, latency or the
 * failure's first line, with the whole error one 详情 away. The endpoint and
 * stream options new-api also offers are left out: tests run auto-detected and
 * non-streaming.
 */

type Status = 'idle' | 'testing' | 'success' | 'error'
type Res = { status: Status; time?: number; error?: string;
  /** 直测官方：逐密钥明细（明细抽屉用），行摘要 x/y 可用 */
  okKeys?: number; totalKeys?: number }
type Failure = { summary: string; details?: string }

const props = defineProps<{ visible: boolean; channel: ChannelItem | null }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()

const CONCURRENCY = 5
const SUMMARY_MAX = 96

const searchTerm = ref('')
const page = ref(1)
const pageSize = ref(30)
const mode = ref<'newapi' | 'direct'>('newapi')
const content = ref('')
// reactive record: each finished model writes its own key — the old ref
// reassignment copied the whole table per model (O(n^2) over a batch).
const results = reactive<Record<string, Res>>({}) as Record<string, Res>
const selected = ref<string[]>([])
const batchRunning = ref(false)
const batchStopping = ref(false)
const details = ref<(Failure & { model: string }) | null>(null)

let stopBatch = false

const models = computed(() =>
  (props.channel?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const filtered = computed(() => {
  const kw = searchTerm.value.trim().toLowerCase()
  return kw ? models.value.filter(m => m.toLowerCase().includes(kw)) : models.value
})

const pagedRows = computed(() =>
  filtered.value
    .slice((page.value - 1) * pageSize.value, page.value * pageSize.value)
    .map(model => ({ model })))

const busy = computed(() =>
  batchRunning.value || Object.values(results).some(r => r.status === 'testing'))

const detailsOpen = computed({
  get: () => details.value !== null,
  set: (v: boolean) => { if (!v) details.value = null }
})

const result = (model: string): Res => results[model] ?? { status: 'idle' }

/** new-api's failure display: the first line collapsed to one line, capped. */
const failure = (model: string): Failure | null => {
  const r = result(model)
  if (r.status !== 'error' || !r.error) return null
  const first = r.error.split(/\r?\n/).map(l => l.trim()).find(Boolean) ?? ''
  const inline = first.replaceAll(/\s+/g, ' ')
  const summary = inline.length > SUMMARY_MAX
    ? inline.slice(0, SUMMARY_MAX).trimEnd() + '...'
    : inline
  const whole = r.error.replaceAll(/\s+/g, ' ')
  return { summary: summary || '-', details: summary === whole ? undefined : r.error }
}

/** new-api's formatResponseTime: ms under a second, then seconds. */
const fmtTime = (secs?: number) => {
  if (typeof secs !== 'number' || !Number.isFinite(secs)) return '-'
  const ms = secs * 1000
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(2)}s`
}

const reset = () => {
  searchTerm.value = ''
  page.value = 1
  for (const k of Object.keys(results)) delete results[k]
  selected.value = []
  batchRunning.value = false
  batchStopping.value = false
  details.value = null
  stopBatch = false
}

const onSelection = (rows: { model: string }[]) => {
  selected.value = rows.map(r => r.model)
}

const runOne = async(model: string) => {
  if (!props.channel) return
  results[model] = { status: 'testing' }
  try {
    if (mode.value === 'direct') {
      const res = await testChannelDirect(props.channel.id, { model, content: content.value })
      const list = ((res.data ?? {}) as { results?: DirectKeyResult[] }).results ?? []
      const okKeys = list.filter(r => r.ok)
      const fastest = okKeys.length > 0 ? Math.min(...okKeys.map(r => r.secs)) : undefined
      if (okKeys.length === 0) {
        const first = list.find(r => r.msg) ?? list[0]
        results[model] = { status: 'error', error: first?.msg ?? '-', okKeys: 0, totalKeys: list.length }
      } else {
        results[model] = { status: 'success', time: fastest, okKeys: okKeys.length, totalKeys: list.length }
      }
      return
    }
    const res = await testChannel(props.channel.id, undefined, { model })
    const r = res.data as unknown as { success: boolean; message: string; time: number }
    results[model] = r.success
      ? { status: 'success', time: r.time }
      : { status: 'error', error: r.message }
  } catch(e) {
    // an HTTP-level failure is the row's result too; the interceptor showed it
    results[model] = { status: 'error', error: e instanceof Error ? e.message : String(e) }
  }
}

/** new-api's batch test: five at a time, a beat between waves, stoppable. */
const runBatch = async(list: string[]) => {
  if (busy.value || list.length === 0) return
  stopBatch = false
  batchRunning.value = true
  batchStopping.value = false
  try {
    for (let i = 0; i < list.length; i += CONCURRENCY) {
      if (stopBatch) break
      await Promise.allSettled(list.slice(i, i + CONCURRENCY).map(m => runOne(m)))
      if (i + CONCURRENCY < list.length && !stopBatch) {
        await new Promise(resolve => setTimeout(resolve, 100))
      }
    }
  } finally {
    batchRunning.value = false
    batchStopping.value = false
  }
}

// 关闭弹窗即停：批测不再对旧渠道发请求，避免结果串进下一个弹窗
const onClosed = () => {
  stopBatch = true
}

const stopBatchRun = () => {
  stopBatch = true
  batchStopping.value = true
}

const copyDetails = async() => {
  if (!details.value?.details) return
  try {
    await navigator.clipboard.writeText(details.value.details)
    ElMessage.success('')
  } catch {
    // clipboard denied: nothing to add over the button still being there
  }
}
</script>

<style lang="scss" scoped>
.test-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.test-controls {
  display: flex;
  flex-direction: column;
  align-items: stretch;
}

.test-mode { margin-bottom: 10px; }

.test-mode-note { margin-bottom: 10px; }

.test-content { margin-bottom: 12px; }

.test-channel { font-weight: 600; }

.test-hint {
  margin: 6px 0 0;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.test-models-head {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  justify-content: space-between;
}

.test-models-title {
  margin: 0 0 2px;
  font-size: 14px;
  font-weight: 500;
}

.test-models-head .test-hint { margin-bottom: 10px; }

.test-search { width: 240px; }

.test-actions { margin-bottom: 10px; }

.test-time { font-size: 13px; color: var(--el-text-color-secondary); }

.test-muted { font-size: 13px; color: var(--el-text-color-secondary); }

.test-failure {
  font-size: 12px;
  line-height: 1.5;
  word-break: break-word;
}

.test-pager {
  justify-content: flex-end;
  margin-top: 10px;
}

.test-detail-model {
  margin: 0 0 12px;
  font-weight: 600;
  word-break: break-all;
}

.test-detail-label {
  margin: 12px 0 4px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.test-detail-text { margin: 0; font-size: 14px; }

.test-detail-pre {
  max-width: 100%;
  padding: 10px;
  margin: 0 0 12px;
  overflow-x: auto;
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
  background: var(--el-fill-color-light);
  border-radius: 4px;
}

@media (max-width: 767px) {
  .test-search { width: 100%; }

  .test-models-head { flex-direction: column; }
}
</style>
