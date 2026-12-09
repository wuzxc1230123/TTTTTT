<template>
  <el-dialog
    v-model="visibleModel"
    :title="$t('nasub.uploadKeys.channelsTitle', { label })"
    width="920px"
    top="8vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <el-tabs v-model="tab">
      <el-tab-pane :label="$t('nasub.uploadKeys.tabChannels')" name="channels">
        <div class="channels-bar">
          <el-select v-model="state" clearable :placeholder="$t('nasub.uploadKeys.stateAll')" @change="reloadChannels">
            <el-option :label="$t('nasub.uploadKeys.state.pending')" value="pending" />
            <el-option :label="$t('nasub.uploadKeys.state.pushing')" value="pushing" />
            <el-option :label="$t('nasub.uploadKeys.state.created')" value="created" />
            <el-option :label="$t('nasub.uploadKeys.state.failed')" value="failed" />
            <el-option :label="$t('nasub.uploadKeys.state.removed')" value="removed" />
          </el-select>
        </div>
        <el-table v-loading="channelsLoading" :data="channelRows" row-key="id">
          <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="130" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.uploadKeys.colState')" prop="state" width="130">
            <template #default="{ row }">
              <el-tag :type="stateTagType(row.state)" size="small">{{ stateText(row.state) }}</el-tag>
              <el-tag v-if="row.excluded" type="info" size="small" class="excluded-tag">
                {{ $t('nasub.uploadKeys.excluded') }}
              </el-tag>
            </template>
          </el-table-column>
          <!-- 站点侧现状快照：与本地意图不一致即点名（自动禁用/站点删除） -->
          <el-table-column :label="$t('nasub.uploadKeys.colSiteState')" width="110">
            <template #default="{ row }">
              <el-tag v-if="row.remoteDeleted" type="danger" size="small">{{ $t('nasub.uploadKeys.siteDeleted') }}</el-tag>
              <el-tag v-else-if="row.cachedStatus === 3" type="danger" size="small">{{ $t('nasub.uploadKeys.siteAuto') }}</el-tag>
              <el-tag v-else-if="row.cachedStatus === 2" type="warning" size="small">{{ $t('nasub.uploadKeys.siteDisabled') }}</el-tag>
              <el-tag v-else-if="row.cachedStatus === 1" type="success" size="small">{{ $t('nasub.uploadKeys.siteEnabled') }}</el-tag>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colGroup')" prop="groupName" min-width="100" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.uploadKeys.colModels')" prop="models" width="70" />
          <el-table-column :label="$t('nasub.uploadKeys.colSplit')" prop="split" width="70" />
          <el-table-column :label="$t('nasub.uploadKeys.colChannelId')" prop="newapiChannelId" width="90">
            <template #default="{ row }">
              <span v-if="row.newapiChannelId" class="label-cell">#{{ row.newapiChannelId }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colTest')" width="80">
            <template #default="{ row }">
              <el-button
                v-if="row.newapiChannelId && !row.remoteDeleted && testChannel"
                link
                type="primary"
                :disabled="testPending.has(row.id)"
                @click="onTestRow(row)"
              >
                {{ $t('nasub.uploadKeys.test') }}
              </el-button>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colAttempts')" prop="attempts" width="70" />
          <el-table-column :label="$t('nasub.uploadKeys.colError')" prop="lastError" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">
              <span :class="{ 'hint-danger': row.state === 'failed' }">{{ row.lastError || '—' }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" width="150">
            <template #default="{ row }">
              <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" />
            </template>
          </el-table-column>
          <template #empty>
            <div class="muted">{{ $t('nasub.uploadKeys.channelsEmpty') }}</div>
          </template>
        </el-table>
        <el-pagination
          v-model:current-page="channelsPage"
          :page-size="PAGE_SIZE"
          :total="channelsTotal"
          layout="total, prev, pager, next"
          class="channels-pager"
          @current-change="loadChannels"
        />
      </el-tab-pane>

      <el-tab-pane :label="$t('nasub.uploadKeys.tabLogs')" name="logs">
        <div class="channels-bar">
          <el-select v-model="logSiteId" clearable :placeholder="$t('nasub.uploadKeys.siteAll')" @change="reloadLogs">
            <el-option v-for="s in logSites" :key="s.id" :label="s.name" :value="s.id" />
          </el-select>
          <el-input
            v-model="logModelName"
            clearable
            :placeholder="$t('nasub.uploadKeys.searchModelPh')"
            class="log-model-input"
            @keyup.enter="reloadLogs"
            @clear="reloadLogs"
          />
          <el-button @click="reloadLogs">{{ $t('nasub.uploadKeys.refresh') }}</el-button>
          <span class="muted">{{ $t('nasub.uploadKeys.logsHint') }}</span>
        </div>
        <el-table v-loading="logsLoading" :data="logRows">
          <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="createdAt" width="150">
            <template #default="{ row }">
              <DateCell :value="row.createdAt ? row.createdAt * 1000 : null" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.uploadKeys.colModel')" prop="modelName" min-width="140" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.uploadKeys.colPrompt')" prop="promptTokens" width="95" />
          <el-table-column :label="$t('nasub.uploadKeys.colCompletion')" prop="completionTokens" width="105" />
          <el-table-column :label="$t('nasub.uploadKeys.colQuota')" prop="quota" width="90" />
          <el-table-column :label="$t('nasub.uploadKeys.colQuotaUsd')" width="90">
            <template #default="{ row }">${{ row.quotaUsd.toFixed(4) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colUseTime')" prop="useTime" width="80">
            <template #default="{ row }">{{ row.useTime }}s</template>
          </el-table-column>
          <template #empty>
            <div class="muted">{{ $t('nasub.uploadKeys.logsEmpty') }}</div>
          </template>
        </el-table>
        <el-pagination
          v-model:current-page="logsPage"
          :page-size="PAGE_SIZE"
          :total="logsTotal"
          layout="total, prev, pager, next"
          class="channels-pager"
          @current-change="loadLogs"
        />
      </el-tab-pane>
    </el-tabs>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import DateCell from '@/components/DateCell/index.vue'
import type { SupplyKeyChannelItem, SupplyKeyChannelState, SupplyKeyLogItem } from '@/api/nasub'

/**
 * 一次提交的「渠道任务 + 请求日志」明细弹窗（工作台与后台密钥管理共用）：
 * 渠道 tab 是推进现状（状态过滤 + 站点现状快照点名 + 渠道测试），日志 tab
 * 是同步抄回的用量明细（站点/模型过滤）。取数函数由宿主按面传入——工作台
 * 面（/nasub/keys）与后台面（/nasub/admin/keys）各带各的端点，组件零感知。
 */
defineOptions({ name: 'NaSubSupplyChannelsDialog' })

/** 分页应答形状（两条取数端点共用）。 */
interface PagedRows<T> { list: T[]; count: number }
/** 渠道测试应答形状。 */
interface TestResult { ok: boolean; msg: string; seconds: number }

const props = defineProps<{
  visible: boolean
  submitId: string
  label: string
  fetchChannels: (submitId: string, params: {
    state?: string
    pageIndex: number
    pageSize: number
  }) => Promise<{ data: PagedRows<SupplyKeyChannelItem> }>
  fetchLogs: (submitId: string, params: {
    modelName?: string
    siteId?: number
    pageIndex: number
    pageSize: number
  }) => Promise<{ data: PagedRows<SupplyKeyLogItem> }>
  /** 渠道测试端点；不给则测试列让位（后台未配权限时同理） */
  testChannel?: (rowId: number) => Promise<{ data: TestResult }>
}>()

const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()

const { t } = useI18n()

const PAGE_SIZE = 10
const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v)
})

const tab = ref<'channels' | 'logs'>('channels')

// ---- 渠道任务 tab ----
const channelsLoading = ref(false)
const channelRows = ref<SupplyKeyChannelItem[]>([])
const channelsTotal = ref(0)
const state = ref('')
const channelsPage = ref(1)

function reloadChannels() {
  channelsPage.value = 1
  loadChannels()
}

async function loadChannels() {
  if (!props.submitId) return
  channelsLoading.value = true
  try {
    const res = await props.fetchChannels(props.submitId, {
      state: state.value || undefined,
      pageIndex: channelsPage.value, pageSize: PAGE_SIZE
    })
    channelRows.value = res.data.list
    channelsTotal.value = res.data.count
  } finally {
    channelsLoading.value = false
  }
}

const stateTagType = (s: SupplyKeyChannelState) =>
  ({ pending: 'warning', pushing: 'primary', created: 'success', failed: 'danger', removed: 'info' })[s] ?? 'info'
const stateText = (s: SupplyKeyChannelState) => t(`nasub.uploadKeys.state.${s}`)

// ---- 请求日志 tab ----
const logsLoading = ref(false)
const logRows = ref<SupplyKeyLogItem[]>([])
const logsTotal = ref(0)
const logModelName = ref('')
const logSiteId = ref<number | undefined>(undefined)
const logsPage = ref(1)

function reloadLogs() {
  logsPage.value = 1
  loadLogs()
}

async function loadLogs() {
  if (!props.submitId) return
  logsLoading.value = true
  try {
    const res = await props.fetchLogs(props.submitId, {
      modelName: logModelName.value || undefined,
      siteId: logSiteId.value || undefined,
      pageIndex: logsPage.value, pageSize: PAGE_SIZE
    })
    logRows.value = res.data.list
    logsTotal.value = res.data.count
  } finally {
    logsLoading.value = false
  }
}

// 日志 tab 的站点过滤选项：来自本提交的渠道行（siteId + 站点名）
const logSites = computed(() => {
  const seen = new Map<number, string>()
  for (const r of channelRows.value) {
    if (!seen.has(r.siteId)) seen.set(r.siteId, r.siteName)
  }
  return Array.from(seen, ([id, name]) => ({ id, name }))
})

// ---- 渠道测试（真实模型调用；失败是结果不是错误） ----
const testPending = reactive(new Set<number>())
async function onTestRow(row: SupplyKeyChannelItem) {
  if (!props.testChannel) return
  testPending.add(row.id)
  try {
    const r = (await props.testChannel(row.id)).data
    if (r.ok) {
      ElMessage.success(t('nasub.uploadKeys.testOk', { secs: r.seconds.toFixed(1) }))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.testFail', { msg: r.msg || '—' }))
    }
  } finally {
    testPending.delete(row.id)
  }
}

// 打开（或换提交）即拉两轮：渠道现状 + 同步日志，进来就见
watch(() => [props.visible, props.submitId], ([visible, submitId]) => {
  if (!visible || !submitId) return
  tab.value = 'channels'
  state.value = ''
  channelsPage.value = 1
  logModelName.value = ''
  logSiteId.value = undefined
  logsPage.value = 1
  loadChannels()
  loadLogs()
})
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.label-cell { font-family: var(--el-font-family-mono, monospace); }

.channels-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;
}

.log-model-input { max-width: 240px; }

.channels-pager { margin-top: 12px; justify-content: flex-end; }

.excluded-tag { margin-left: 4px; }

.hint-danger { color: var(--el-color-danger); }
</style>
