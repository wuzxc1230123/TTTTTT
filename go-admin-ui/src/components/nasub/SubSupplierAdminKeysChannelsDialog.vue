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
    <!-- 渠道明细单面（与后台密钥管理页的明细弹窗同款布局）：搜索（渠道名
         称/站点/供应商/状态/时间）+ 清单 + 分页，托管给 ProTable（弹窗内
         panels 关掉——弹窗自己是面板）。请求日志 tab 已退役——用量明细看
         「请求日志」页的平铺检索面。 -->
    <ProTable :table="channelTable" row-key="id" :panels="false">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.colChannelName')">
          <el-input v-model="channelTable.query.channelName" clearable :placeholder="$t('nasub.uploadKeys.searchChannelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.colSite')">
          <el-input v-model="channelTable.query.siteName" clearable :placeholder="$t('nasub.uploadKeys.searchSitePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.keysAdmin.owner')">
          <el-input v-model="channelTable.query.owner" clearable :placeholder="$t('nasub.keysAdmin.ownerPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.colState')">
          <!-- 渠道状态与行上开关同口径：启用=建成且在场，停用=摘出或站点
               侧停用；五个密钥/渠道面统一「全部/启用/停用」、默认启用 -->
          <el-select v-model="channelTable.query.status">
            <el-option :label="$t('nasub.keysPortal.statusAll')" :value="0" />
            <el-option :label="$t('nasub.keysPortal.statusEnabled')" :value="1" />
            <el-option :label="$t('nasub.keysPortal.statusDisabled')" :value="2" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.requestLogs.time')">
          <el-date-picker
            v-model="channelTable.query.timeRange"
            type="datetimerange"
            value-format="X"
            clearable
            @change="channelTable.search()"
          />
        </el-form-item>
      </template>

      <!-- 渠道名是站点侧推送名（标签-日期-时间-随机码，按名找回的唯一
           锚）；站点单列成列——同批落在多个站点，靠它分清彼此 -->
      <el-table-column :label="$t('nasub.uploadKeys.colChannelName')" prop="channelName" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">
          <span v-if="row.channelName" class="label-cell">{{ row.channelName }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="90" show-overflow-tooltip />
      <!-- 模型：冻结名单随行（模型测试弹窗的清单源同款） -->
      <el-table-column :label="$t('nasub.uploadKeys.colModel')" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">{{ row.modelNames?.join(', ') || '—' }}</template>
      </el-table-column>
      <!-- 已用额度（日志口径折美元，与结算账单同源；聚批行上是整渠道
           的消耗，与同伴行同值） -->
      <el-table-column :label="$t('nasub.uploadKeys.colUsedQuota')" width="95">
        <template #default="{ row }">
          <span v-if="row.newapiChannelId" class="money-cell">${{ money(row.usedUsd) }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <!-- 时间：渠道行最后更新（推进/停启/换钥都算），精确到秒 -->
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" width="160">
        <template #default="{ row }">
          <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colError')" prop="lastError" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">
          <span :class="{ 'hint-danger': row.state === 'failed' }">{{ row.lastError || '—' }}</span>
          <el-button
            v-if="row.newapiChannelId && !row.remoteDeleted"
            link
            type="primary"
            :disabled="testPending.has(row.id)"
            @click="onTestRow(row)"
          >
            {{ $t('nasub.uploadKeys.test') }}
          </el-button>
        </template>
      </el-table-column>
      <!-- 状态即开关：停用/启用拨开关——落意图当场下发站点（聚批有同伴
           走摘钥/接回，独占渠道走渠道级）。开关读数跟站点走：摘出 = 灭
           灯；脏标/请求在途 = 本地意图；干净 = 站点现状快照，自动禁用
           照常点名（拨回即重推启用）；站点删除/未建成不可拨 -->
      <el-table-column :label="$t('nasub.uploadKeys.colState')" width="120">
        <template #default="{ row }">
          <el-tag v-if="row.remoteDeleted" type="danger" size="small">{{ $t('nasub.uploadKeys.siteDeleted') }}</el-tag>
          <template v-else-if="canToggle(row)">
            <el-switch
              v-permisaction="STATUS_PERMISSACTION"
              :model-value="switchValue(row)"
              :active-value="1"
              :inactive-value="2"
              :disabled="rowBusy(row.id)"
              @change="(v: number) => onSwitch(row, v)"
            />
            <div v-if="rowBusy(row.id) || row.statusDirty" class="site-anomaly site-pending">
              {{ $t('nasub.channels.syncing') }}
            </div>
            <div v-else-if="row.cachedStatus === 3" class="site-anomaly">{{ $t('nasub.uploadKeys.siteAuto') }}</div>
          </template>
          <el-tag v-else :type="stateTagType(row.state)" size="small">{{ stateText(row.state) }}</el-tag>
          <el-tag v-if="row.excluded" type="info" size="small" class="excluded-tag">
            {{ $t('nasub.uploadKeys.excluded') }}
          </el-tag>
          <el-tag v-if="row.stateReadStatus !== 'healthy' && !row.remoteDeleted" type="info" size="small">
            {{ $t(`nasub.uploadKeys.readback.${row.stateReadStatus}`) }}
          </el-tag>
        </template>
      </el-table-column>

      <template #empty>
        <div class="muted">{{ $t('nasub.uploadKeys.channelsEmpty') }}</div>
      </template>
    </ProTable>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import { money } from '@/utils/format'
import { useTable } from '@/composables'
import { listAdminKeyChannels, setAdminChannelStatus, testAdminKeyChannel, type SupplyKeyChannelItem, type SupplyKeyChannelState } from '@/api/nasub'

/**
 * 后台「子供应商管理」弹窗专用的渠道明细弹窗（操作列「渠道管理」打开）：
 * 与后台密钥管理页的明细弹窗同款单面渠道清单——搜索五条件（渠道名称/
 * 站点/供应商模糊 + 状态：启用/禁用/全部，站点侧现状口径与渠道管理同款
 * + 时间范围）+ 七列（渠道名称/站点/模型/已用额度/时间/最近错误/状态）
 * + 分页，托管给 ProTable（弹窗内 panels 关掉）；无请求日志 tab（用量明
 * 细看「请求日志」页）。行级启停开关下发站点（本地意图落库后当场推，未
 * 同步由对账轮续推），权限沿用宿主面板的停启按钮位（nasub:adminkeys:
 * status）；行级「测试」保留在最近错误列（宿主面板没有「测试连接」按钮
 * 位）。端点取后台面（/nasub/admin/keys），只服务子供应商弹窗面板
 * （SubSupplierAdminKeysPanel），与其他密钥入口的弹窗互不复用。
 */
defineOptions({ name: 'NaSubSubSupplierAdminKeysChannelsDialog' })

/** 行级启停开关的按钮位（v-permisaction），沿用后台密钥管理的停启位。 */
const STATUS_PERMISSACTION = ['nasub:adminkeys:status']

const props = defineProps<{
  visible: boolean
  submitId: string
  label: string
}>()

const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()

const { t } = useI18n()

const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v)
})

// ---- 渠道明细（搜索 + 分页托管给 ProTable/useTable）----
const channelTable = useTable<SupplyKeyChannelItem, {
  channelName?: string; siteName?: string; owner?: string; status?: number
  /** [起, 止] unix 秒字符串（value-format X）；空 = 不限 */
  timeRange?: [string, string] | null
}>({
  api: q => listAdminKeyChannels(props.submitId, {
    channelName: q.channelName?.trim() || undefined,
    siteName: q.siteName?.trim() || undefined,
    owner: q.owner?.trim() || undefined,
    status: q.status || undefined,
    start: q.timeRange?.[0] ? Number(q.timeRange[0]) : undefined,
    end: q.timeRange?.[1] ? Number(q.timeRange[1]) : undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 弹窗常挂（内容随 v-model 显隐）：首取等打开并拿到 submitId 再走
  immediate: false,
  defaultQuery: () => ({
    channelName: undefined, siteName: undefined, owner: undefined, status: 1, timeRange: undefined
  })
})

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
  const enabled = value === 1
  // 乐观意图（在途显示读它；失败回滚）
  row.wantStatus = value
  pendingRows.add(row.id)
  try {
    const r = (await setAdminChannelStatus(row.id, enabled)).data
    if (r?.synced) {
      ElMessage.success(t(enabled ? 'nasub.channels.enableSynced' : 'nasub.channels.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.channels.syncPending', { msg: r?.message || '—' }))
    }
    await channelTable.getList()
  } catch {
    row.wantStatus = enabled ? 2 : 1
  } finally {
    pendingRows.delete(row.id)
  }
}

// ---- 行级渠道测试（真实模型调用；失败是结果不是错误） ----
const testPending = reactive(new Set<number>())
async function onTestRow(row: SupplyKeyChannelItem) {
  testPending.add(row.id)
  try {
    const r = (await testAdminKeyChannel(row.id)).data
    if (r.ok) {
      ElMessage.success(t('nasub.uploadKeys.testOk', { secs: r.seconds.toFixed(1) }))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.testFail', { msg: r.msg || '—' }))
    }
  } finally {
    testPending.delete(row.id)
  }
}

// 打开（或换提交）即拉渠道现状：查询归位、回第一页，进来就见
watch(() => [props.visible, props.submitId], ([visible, submitId]) => {
  if (!visible || !submitId) return
  void channelTable.resetQuery()
})
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.label-cell { font-family: var(--el-font-family-mono, monospace); }

.money-cell { font-family: var(--el-font-family-mono, monospace); }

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
