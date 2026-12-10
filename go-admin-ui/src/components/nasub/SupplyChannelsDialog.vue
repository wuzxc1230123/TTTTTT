<template>
  <el-dialog
    v-model="visibleModel"
    :title="$t('nasub.uploadKeys.channelsTitle', { label })"
    width="860px"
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
          <!-- 渠道名是站点侧推送名（标签-日期-时间-随机码，按名找回的唯一锚）；
               站点名挂副行——同一批落在多个站点，没它行就分不清彼此 -->
          <el-table-column :label="$t('nasub.uploadKeys.colChannelName')" prop="channelName" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">
              <div v-if="row.channelName" class="channel-cell">
                <span class="label-cell">{{ row.channelName }}</span>
                <span class="muted sub-line">{{ row.siteName }}</span>
              </div>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 脱敏钥（首 4 + **** + 尾 4）：给人对行用，明文永不回显 -->
          <el-table-column :label="$t('nasub.uploadKeys.colKeyMasked')" width="150">
            <template #default="{ row }">
              <span v-if="row.keyMasked" class="label-cell">{{ row.keyMasked }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 成功率 = 成功/(成功+失败)（日志口径：消费日志数成功、错误日志
               数失败，保留期 30 天即窗口）；聚批渠道行与同伴行同值 -->
          <el-table-column :label="$t('nasub.uploadKeys.colSuccessRate')" width="90">
            <template #default="{ row }">
              <span v-if="row.reqSuccess + row.reqFailed > 0" class="rate-cell" :class="rateClass(row)">
                {{ row.successRate.toFixed(1) }}%
              </span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 已用额度（日志口径折美元，与结算账单同源；聚批行上是整渠道
               的消耗，与同伴行同值） -->
          <el-table-column :label="$t('nasub.uploadKeys.colUsedQuota')" width="100">
            <template #default="{ row }">
              <span v-if="row.newapiChannelId" class="money-cell">${{ money(row.usedUsd) }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.uploadKeys.colError')" prop="lastError" min-width="180" show-overflow-tooltip>
            <template #default="{ row }">
              <span :class="{ 'hint-danger': row.state === 'failed' }">{{ row.lastError || '—' }}</span>
              <el-button
                v-if="row.newapiChannelId && !row.remoteDeleted && testChannel"
                link
                type="primary"
                :disabled="testPending.has(row.id)"
                @click="onTestRow(row)"
              >
                {{ $t('nasub.uploadKeys.test') }}
              </el-button>
            </template>
          </el-table-column>
          <!-- 状态即开关（宿主给了行级启停端点时）：停用/启用拨开关——落
               意图当场下发站点（聚批有同伴走摘钥/接回，独占渠道走渠道级）。
               开关读数跟站点走：摘出 = 灭灯；脏标/请求在途 = 本地意图；干净
               = 站点现状快照，自动禁用照常点名（拨回即重推启用）；站点删
               除/未建成不可拨。没给端点的宿主（工作台面）退回推送状态标签 -->
          <el-table-column :label="$t('nasub.uploadKeys.colState')" width="130">
            <template #default="{ row }">
              <el-tag v-if="row.remoteDeleted" type="danger" size="small">{{ $t('nasub.uploadKeys.siteDeleted') }}</el-tag>
              <template v-else-if="canToggle(row)">
                <el-switch
                  v-if="setRowStatus && statusPermisaction && statusPermisaction.length"
                  v-permisaction="statusPermisaction"
                  :model-value="switchValue(row)"
                  :active-value="1"
                  :inactive-value="2"
                  :disabled="rowBusy(row.id)"
                  @change="(v: number) => onSwitch(row, v)"
                />
                <el-tag v-else type="success" size="small">{{ $t('nasub.uploadKeys.state.created') }}</el-tag>
                <div v-if="setRowStatus && (rowBusy(row.id) || row.statusDirty)" class="site-anomaly site-pending">
                  {{ $t('nasub.channels.syncing') }}
                </div>
                <div v-else-if="row.cachedStatus === 3" class="site-anomaly">{{ $t('nasub.uploadKeys.siteAuto') }}</div>
              </template>
              <el-tag v-else :type="stateTagType(row.state)" size="small">{{ stateText(row.state) }}</el-tag>
              <el-tag v-if="row.excluded" type="info" size="small" class="excluded-tag">
                {{ $t('nasub.uploadKeys.excluded') }}
              </el-tag>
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
import { money } from '@/utils/format'
import type { SupplyKeyChannelItem, SupplyKeyChannelState, SupplyKeyLogItem } from '@/api/nasub'

/**
 * 一次提交的「渠道任务 + 请求日志」明细弹窗（工作台与后台密钥管理共用）：
 * 渠道 tab 是推进现状的六列清单（渠道名/脱敏钥/成功率/已用额度/最近错误/
 * 状态）——行级启停开关只在宿主给了端点与权限码时出现（后台面，本地意图
 * 落库后当场下发站点；工作台面无行级端点，退回推送状态标签），日志 tab 是
 * 同步抄回的用量明细（站点/模型过滤）。取数与写函数由宿主按面传入——工作
 * 台面（/nasub/keys）与后台面（/nasub/admin/keys）各带各的端点，组件零感知。
 */
defineOptions({ name: 'NaSubSupplyChannelsDialog' })

/** 分页应答形状（两条取数端点共用）。 */
interface PagedRows<T> { list: T[]; count: number }
/** 渠道测试应答形状。 */
interface TestResult { ok: boolean; msg: string; seconds: number }
/** 行级启停应答形状（同步结果：未同步到的原因在 message）。 */
interface RowStatusResult { synced?: boolean; message?: string }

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
  /** 渠道测试端点；不给则测试入口让位（后台未配权限时同理） */
  testChannel?: (rowId: number) => Promise<{ data: TestResult }>
  /** 行级启停端点（建成行才有状态可拨）；不给则状态列退回推送状态标签 */
  setRowStatus?: (rowId: number, enabled: boolean) => Promise<{ data?: RowStatusResult }>
  /** 行级启停开关的按钮位（v-permisaction）；与 setRowStatus 成对给 */
  statusPermisaction?: string[]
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

// ---- 行级启停（参考模型配置页：状态即开关；busy 挂行） ----
const pendingRows = reactive(new Set<number>())
const rowBusy = (id: number) => pendingRows.has(id)

// 建成且站点侧还在的行才有状态可拨（pending/failed/removed 与站点已删的
// 行不可拨——后端同口径拒绝）
const canToggle = (row: SupplyKeyChannelItem) =>
  row.state === 'created' && !!row.newapiChannelId && !row.remoteDeleted

// 开关读数三段（定时回读刷的快照在页面上「跟站点走」）：
//   摘出 = 灭灯（本钥不在站点钥串里）；在途（请求中/脏标）= 本地意图；
//   干净 = 站点现状（快照未知退意图兜底）——站点被自动禁用/他处禁用时
//   开关如实灭灯，异常点名在下面，拨回即重推启用
const switchValue = (row: SupplyKeyChannelItem): 1 | 2 => {
  if (row.excluded) return 2
  if (rowBusy(row.id) || row.statusDirty) return row.wantStatus === 1 ? 1 : 2
  if (row.cachedStatus === 1) return 1
  if (row.cachedStatus === 2 || row.cachedStatus === 3) return 2
  return row.wantStatus === 1 ? 1 : 2
}

// 拨开关：后端落完意图当场下发站点——synced=true 直报「已同步到站点」；
// 未同步（站点繁忙/停用/失败）意图已保存，如实报「稍后自动重试」；请求
// 本身失败回滚（拦截器已上报）
async function onSwitch(row: SupplyKeyChannelItem, value: number) {
  if (!props.setRowStatus) return
  const enabled = value === 1
  // 乐观意图（在途显示读它；失败回滚）
  row.wantStatus = value
  pendingRows.add(row.id)
  try {
    const r = (await props.setRowStatus(row.id, enabled)).data
    if (r?.synced) {
      ElMessage.success(t(enabled ? 'nasub.channels.enableSynced' : 'nasub.channels.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.channels.syncPending', { msg: r?.message || '—' }))
    }
    await loadChannels()
  } catch {
    row.wantStatus = enabled ? 2 : 1
  } finally {
    pendingRows.delete(row.id)
  }
}

// ---- 成功率读色：95+ 从容、80~95 提醒、80 以下点名 ----
const rateClass = (row: SupplyKeyChannelItem) =>
  row.successRate >= 95 ? 'rate-good' : row.successRate >= 80 ? 'rate-warn' : 'rate-bad'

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

// 渠道名一行、站点名一行——同批多站点的行由此分清彼此
.channel-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.4;

  .sub-line { font-size: 12px; }
}

.money-cell,
.rate-cell { font-family: var(--el-font-family-mono, monospace); }

.rate-good { color: var(--el-color-success); }

.rate-warn { color: var(--el-color-warning); }

.rate-bad { color: var(--el-color-danger); }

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

// 自动禁用快照行跟在开关下面点名：异常还在看得到，拨回开关就是处置手段；
// 同步中是中性口径（意图已保存，站点在续推路上）
.site-anomaly {
  margin-top: 2px;
  font-size: 12px;
  line-height: 1.3;
  color: var(--el-color-danger);

  &.site-pending { color: var(--el-color-warning); }
}
</style>
