<template>
  <div class="channels-admin-panel">
    <ProTable :table="table" row-key="id">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.colChannelName')">
          <el-input v-model="table.query.channelName" clearable :placeholder="$t('nasub.uploadKeys.searchChannelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.colSite')">
          <el-input v-model="table.query.siteName" clearable :placeholder="$t('nasub.uploadKeys.searchSitePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.supplier')">
          <el-input v-model="table.query.owner" clearable :placeholder="$t('nasub.keysAdmin.ownerPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.colState')">
          <!-- 渠道状态与行上开关同口径：启用=建成且在场，停用=摘出或站点
               侧停用；五个密钥/渠道面统一「全部/启用/停用」、默认启用 -->
          <el-select v-model="table.query.status">
            <el-option :label="$t('nasub.keysPortal.statusAll')" :value="0" />
            <el-option :label="$t('nasub.keysPortal.statusEnabled')" :value="1" />
            <el-option :label="$t('nasub.keysPortal.statusDisabled')" :value="2" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.requestLogs.time')">
          <el-date-picker
            v-model="table.query.timeRange"
            type="datetimerange"
            value-format="X"
            clearable
            @change="table.search()"
          />
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.channels.supplier')" prop="ownerName" min-width="110" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.uploadKeys.label')" prop="label" min-width="130" show-overflow-tooltip />
      <!-- 渠道名与站点分列成列：同批落在多个站点，靠站点分清彼此 -->
      <el-table-column :label="$t('nasub.uploadKeys.colChannelName')" prop="channelName" min-width="180" show-overflow-tooltip>
        <template #default="{ row }">{{ row.channelName || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="100" show-overflow-tooltip />
      <!-- 模型：冻结名单随行 -->
      <el-table-column :label="$t('nasub.uploadKeys.colModel')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ row.modelNames?.join(', ') || '—' }}</template>
      </el-table-column>
      <!-- 已用额度（日志口径折美元，与结算账单同源；聚批行上是整渠道
           的消耗，与同伴行同值） -->
      <el-table-column :label="$t('nasub.uploadKeys.colUsedQuota')" min-width="100">
        <template #default="{ row }">
          <span v-if="row.newapiChannelId" class="money-cell">${{ money(row.usedUsd) }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" min-width="160">
        <template #default="{ row }">
          <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colError')" prop="lastError" min-width="170" show-overflow-tooltip>
        <template #default="{ row }">
          <span :class="{ 'hint-danger': row.state === 'failed' }">{{ row.lastError || '—' }}</span>
        </template>
      </el-table-column>

      <!-- 站点侧现状：建成行即开关（行级启停——落意图后当场下发站点：聚批
           有同伴走摘钥/接回，独占渠道走渠道级）。开关读数跟站点走：摘出 =
           灭灯（本钥不在串里）；脏标/请求在途 = 本地意图 + 点名「同步中」；
           干净 = 站点现状（定时回读每 2 分钟刷快照，他处改了这里如实显示），
           自动禁用照常点名（拨回即重推启用），站点删除/未建成不可拨 -->
      <el-table-column :label="$t('nasub.uploadKeys.colState')" prop="status" width="120">
        <template #default="{ row }">
          <el-tag v-if="row.remoteDeleted" type="danger" size="small">{{ $t('nasub.uploadKeys.siteDeleted') }}</el-tag>
          <template v-else-if="canToggle(row)">
            <el-switch
              v-permisaction="['nasub:adminchannels:status']"
              :model-value="switchValue(row)"
              :active-value="1"
              :inactive-value="2"
              :disabled="rowBusy(row.id)"
              @change="(v: number) => onSwitch(row, v)"
            />
            <div v-if="rowBusy(row.id) || row.statusDirty" class="site-anomaly site-pending">{{ $t('nasub.channels.syncing') }}</div>
            <div v-else-if="row.cachedStatus === 3" class="site-anomaly">{{ $t('nasub.uploadKeys.siteAuto') }}</div>
          </template>
          <el-tag v-else-if="row.cachedStatus === 3" type="danger" size="small">{{ $t('nasub.uploadKeys.siteAuto') }}</el-tag>
          <el-tag v-else-if="row.cachedStatus === 2" type="warning" size="small">{{ $t('nasub.uploadKeys.siteDisabled') }}</el-tag>
          <el-tag v-else-if="row.cachedStatus === 1" type="success" size="small">{{ $t('nasub.uploadKeys.siteEnabled') }}</el-tag>
          <el-tag v-else :type="stateTagType(row.state)">{{ stateText(row.state) }}</el-tag>
          <el-tag v-if="row.stateReadStatus !== 'healthy' && !row.remoteDeleted" type="info" size="small">
            {{ $t(`nasub.uploadKeys.readback.${row.stateReadStatus}`) }}
          </el-tag>
        </template>
      </el-table-column>
      <template #actions="{ row }">
        <el-button
          v-if="row.newapiChannelId && !row.remoteDeleted"
          v-permisaction="['nasub:adminchannels:test']"
          link
          type="primary"
          :disabled="rowBusy(row.id) || testLoading"
          @click="testRow(row)"
        >
          {{ $t('nasub.uploadKeys.test') }}
        </el-button>
      </template>

      <template #empty>
        <div class="muted">{{ $t('nasub.uploadKeys.channelsEmpty') }}</div>
      </template>
    </ProTable>
    <el-dialog v-model="testVisible" :title="$t('nasub.uploadKeys.test')" width="600px" append-to-body>
      <p>{{ testName }}</p>
      <div v-loading="testLoading" style="min-height: 80px">
        <el-alert v-if="testResult" :type="testResult.ok ? 'success' : 'error'" :closable="false" :title="testResult.ok ? $t('nasub.uploadKeys.testOk', { secs: testResult.seconds.toFixed(2) }) : $t('nasub.uploadKeys.testFail', { msg: testResult.msg || '—' })" />
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import { money } from '@/utils/format'
import { useTable } from '@/composables'
import {
  listChannelTypes, listAdminChannels, testAdminKeyChannel, setAdminChannelStatus,
  type ChannelTypeItem
} from '@/api/nasub'
import type { SupplyKeyChannelState } from '@/api/nasub/keys'
import type { AdminSupplyKeyChannelItem } from '@/api/nasub/adminChannels'

/**
 * 后台「渠道管理」面板（配置与运维目录）：跨提交跨站点的全局渠道清单
 * ——每行带所属提交（标签/幂等键/提交人）指回密钥管理页。搜索七条件：
 * 标签/渠道名称/站点/供应商模糊、渠道分类精确、状态（启用/禁用/全部，
 * 站点侧现状口径）、时间范围（渠道行 updated_at）；九列清单（供应商/
 * 标签/渠道名称/站点/模型/已用额度/时间/最近错误/状态）。行级启停（状
 * 态列的开关——聚批渠道有同伴走摘钥/接回，独占渠道走渠道级启停，本地
 * 意图先落库、对账轮下发站点）+ 渠道测试（复用后台测试端点，真实模型调
 * 用，失败是结果不是错误）；下线/重推是密钥级操作，留在密钥管理页按提
 * 交下发。可见性由菜单与按钮位（nasub:adminchannels:test/status）控制。
 */
defineOptions({ name: 'NaSubChannelsAdminPanel' })

const { t } = useI18n()

const stateTagType = (s: SupplyKeyChannelState) =>
  ({ pending: 'warning', pushing: 'primary', created: 'success', failed: 'danger', removed: 'info' })[s] ?? 'info'
const stateText = (s: SupplyKeyChannelState) => t(`nasub.uploadKeys.state.${s}`)

// 分类过滤选项：启用目录（与密钥管理面板同源）
const types = ref<ChannelTypeItem[]>([])

onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = res.data ?? []
  } catch { /* 拦截器已上报 */ }
})

// ---- 全部渠道清单 ----
const table = useTable<AdminSupplyKeyChannelItem, {
  status?: number; siteName?: string; channelType?: string
  label?: string; channelName?: string; owner?: string
  /** [起, 止] unix 秒字符串（value-format X）；空 = 不限 */
  timeRange?: [string, string] | null
}>({
  api: q => listAdminChannels({
    status: q.status || undefined, siteName: q.siteName?.trim() || undefined,
    channelType: q.channelType || undefined, label: q.label?.trim() || undefined,
    channelName: q.channelName?.trim() || undefined, owner: q.owner?.trim() || undefined,
    start: q.timeRange?.[0] ? Number(q.timeRange[0]) : undefined,
    end: q.timeRange?.[1] ? Number(q.timeRange[1]) : undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({
    status: 1, siteName: undefined, channelType: undefined,
    label: undefined, channelName: undefined, owner: undefined, timeRange: undefined
  })
})

// ---- 行级启停 / 渠道测试（行级 busy 共用） ----
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// 建成且站点侧还在的行才有状态可拨（pending/failed/removed 与站点已删的
// 行不可拨——后端同口径拒绝）
const canToggle = (row: AdminSupplyKeyChannelItem) =>
  row.state === 'created' && !!row.newapiChannelId && !row.remoteDeleted

// 开关读数三段（定时回读刷的快照在页面上「跟站点走」）：
//   摘出 = 灭灯（本钥不在站点钥串里）；在途（请求中/脏标）= 本地意图；
//   干净 = 站点现状（快照未知退意图兜底）——站点被自动禁用/他处禁用时
//   开关如实灭灯，异常点名在下面，拨回即重推启用
const switchValue = (row: AdminSupplyKeyChannelItem): 1 | 2 => {
  if (row.excluded) return 2
  if (rowBusy(row.id) || row.statusDirty) return row.wantStatus === 1 ? 1 : 2
  if (row.cachedStatus === 1) return 1
  if (row.cachedStatus === 2 || row.cachedStatus === 3) return 2
  return row.wantStatus === 1 ? 1 : 2
}

// 拨开关：后端落完意图当场下发站点——synced=true 直报「已同步到站点」；
// 未同步（站点繁忙/停用/失败）意图已保存，如实报「稍后自动重试」；请求
// 本身失败回滚（拦截器已上报）。行级开关会回卷密钥状态（全行熄灯即停
// 用、点亮任一行即启用），密钥管理页的开关跟着一致
async function onSwitch(row: AdminSupplyKeyChannelItem, value: number) {
  const enabled = value === 1
  // 乐观意图（在途显示读它；失败回滚）
  const previous = row.wantStatus
  row.wantStatus = value
  pendingRows.value.add(row.id)
  try {
    const r = (await setAdminChannelStatus(row.id, enabled)).data
    if (r?.synced) {
      ElMessage.success(t(enabled ? 'nasub.channels.enableSynced' : 'nasub.channels.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.channels.syncPending', { msg: r?.message || '—' }))
    }
    await table.getList()
  } catch {
    row.wantStatus = previous
  } finally {
    pendingRows.value.delete(row.id)
  }
}

const testVisible = ref(false)
const testLoading = ref(false)
const testName = ref('')
const testResult = ref<{ ok: boolean; msg: string; seconds: number } | null>(null)
async function testRow(row: AdminSupplyKeyChannelItem) {
  testName.value = row.channelName || row.label
  testResult.value = null
  testVisible.value = true
  testLoading.value = true
  pendingRows.value.add(row.id)
  try {
    testResult.value = (await testAdminKeyChannel(row.id)).data
  } catch {
    testVisible.value = false
  } finally {
    testLoading.value = false
    pendingRows.value.delete(row.id)
  }
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.list-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;

  .list-title {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--el-text-color-primary);
  }
}

.submit-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.4;

  .sub-line { font-size: 12px; }
}

.label-cell { font-family: var(--el-font-family-mono, monospace); }

.money-cell { font-family: var(--el-font-family-mono, monospace); }

.state-select, .site-select { min-width: 140px; }

.excluded-tag { margin-left: 4px; }

// 自动禁用快照行跟在开关下面点名：异常还在看得到，拨回开关就是处置手段；
// 同步中是中性口径（意图已保存，站点在续推路上）
.site-anomaly {
  margin-top: 2px;
  font-size: 12px;
  line-height: 1.3;
  color: var(--el-color-danger);

  &.site-pending { color: var(--el-color-warning); }
}

.hint-danger { color: var(--el-color-danger); }
</style>
