<template>
  <div class="channels-admin-panel">
    <!-- 说明条：全局视角与只读口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.channels.hint') }}</el-alert>

    <!-- 全部渠道：跨提交跨站点，每行指回密钥管理页的那次提交 -->
    <div class="list-head">
      <h3 class="list-title">{{ $t('nasub.channels.listTitle') }}</h3>
      <el-button link type="primary" @click="table.getList()">{{ $t('nasub.uploadKeys.refresh') }}</el-button>
    </div>
    <ProTable :table="table" row-key="id">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.colState')">
          <el-select v-model="table.query.state" clearable :placeholder="$t('nasub.uploadKeys.stateAll')" class="state-select">
            <el-option v-for="s in STATES" :key="s" :label="$t(`nasub.uploadKeys.state.${s}`)" :value="s" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.colSite')">
          <el-select v-model="table.query.siteId" clearable filterable :placeholder="$t('nasub.uploadKeys.siteAll')" class="site-select">
            <el-option v-for="s in sites" :key="s.id" :label="s.name" :value="s.id" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.channels.colSubmit')" min-width="200" show-overflow-tooltip fixed="left">
        <template #default="{ row }">
          <div class="submit-cell">
            <span class="label-cell">{{ row.label }}</span>
            <span class="muted sub-line">{{ row.submitId }} · {{ row.ownerName }}</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="130" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.uploadKeys.colState')" prop="state" width="140">
        <template #default="{ row }">
          <el-tag :type="stateTagType(row.state)" size="small">{{ stateText(row.state) }}</el-tag>
          <el-tag v-if="row.excluded" type="info" size="small" class="excluded-tag">
            {{ $t('nasub.uploadKeys.excluded') }}
          </el-tag>
        </template>
      </el-table-column>
      <!-- 站点侧现状：建成行即开关（行级启停——落意图后当场下发站点：聚批
           有同伴走摘钥/接回，独占渠道走渠道级）。开关读数跟站点走：摘出 =
           灭灯（本钥不在串里）；脏标/请求在途 = 本地意图 + 点名「同步中」；
           干净 = 站点现状（定时回读每 2 分钟刷快照，他处改了这里如实显示），
           自动禁用照常点名（拨回即重推启用），站点删除/未建成不可拨 -->
      <el-table-column :label="$t('nasub.uploadKeys.colSiteState')" width="120">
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
      <!-- 渠道消耗（日志口径，与结算账单同源）：该站点渠道的请求日志配
           额合计折美元——日志同步每 60 秒一轮，本地日志与站点日志逐行
           一致（已对账），消耗永远对得上账单；聚批渠道行上是整渠道的
           消耗（与同伴行同值）；日志保留 30 天，口径即近 30 天 -->
      <el-table-column :label="$t('nasub.channels.colUsed')" prop="usedUsd" width="110">
        <template #default="{ row }">
          <span v-if="row.newapiChannelId" class="money-cell">${{ money(row.usedUsd) }}</span>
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

      <template #actions="{ row }">
        <el-button
          v-if="row.newapiChannelId && !row.remoteDeleted"
          v-permisaction="['nasub:adminchannels:test']"
          link
          type="primary"
          :disabled="rowBusy(row.id)"
          @click="testRow(row)"
        >
          {{ $t('nasub.uploadKeys.test') }}
        </el-button>
      </template>

      <template #empty>
        <div class="muted">{{ $t('nasub.uploadKeys.channelsEmpty') }}</div>
      </template>
    </ProTable>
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
  listChannelTypes, listSites, listAdminChannels, testAdminKeyChannel, setAdminChannelStatus,
  type ChannelTypeItem, type SiteItem
} from '@/api/nasub'
import type { SupplyKeyChannelState } from '@/api/nasub/keys'
import type { AdminSupplyKeyChannelItem } from '@/api/nasub/adminChannels'

/**
 * 后台「渠道管理」面板（配置与运维目录）：跨提交跨站点的全局渠道清单
 * ——每行带所属提交（标签/幂等键/提交人）指回密钥管理页。行级启停（站
 * 点侧现状列的开关——聚批渠道有同伴走摘钥/接回，独占渠道走渠道级启停，
 * 本地意图先落库、对账轮下发站点）+ 渠道测试（复用后台测试端点，真实模
 * 型调用，失败是结果不是错误）；下线/重推是密钥级操作，留在密钥管理页
 * 按提交下发。可见性由菜单与按钮位（nasub:adminchannels:test/status）
 * 控制。
 */
defineOptions({ name: 'NaSubChannelsAdminPanel' })

const { t } = useI18n()

const STATES: SupplyKeyChannelState[] = ['pending', 'pushing', 'created', 'failed', 'removed']
const stateTagType = (s: SupplyKeyChannelState) =>
  ({ pending: 'warning', pushing: 'primary', created: 'success', failed: 'danger', removed: 'info' })[s] ?? 'info'
const stateText = (s: SupplyKeyChannelState) => t(`nasub.uploadKeys.state.${s}`)

// 分类与站点过滤选项：启用目录（与密钥管理面板同源）
const types = ref<ChannelTypeItem[]>([])
const sites = ref<SiteItem[]>([])
onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = (res.data ?? []).filter(item => item.enabled)
  } catch { /* 拦截器已上报 */ }
  try {
    const res = await listSites({ status: 'enabled', pageIndex: 1, pageSize: 100 })
    sites.value = res.data?.list ?? []
  } catch { /* 拦截器已上报 */ }
})

// ---- 全部渠道清单 ----
const table = useTable<AdminSupplyKeyChannelItem, {
  state?: string; siteId?: number; channelType?: string; label?: string
}>({
  api: q => listAdminChannels({
    state: q.state || undefined, siteId: q.siteId || undefined,
    channelType: q.channelType || undefined, label: q.label || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({ state: undefined, siteId: undefined, channelType: undefined, label: undefined })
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
    row.wantStatus = enabled ? 2 : 1
  } finally {
    pendingRows.value.delete(row.id)
  }
}

async function testRow(row: AdminSupplyKeyChannelItem) {
  pendingRows.value.add(row.id)
  try {
    const r = (await testAdminKeyChannel(row.id)).data
    if (r.ok) {
      ElMessage.success(t('nasub.uploadKeys.testOk', { secs: r.seconds.toFixed(1) }))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.testFail', { msg: r.msg || '—' }))
    }
  } finally {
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
