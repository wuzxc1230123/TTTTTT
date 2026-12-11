<template>
  <div class="lost-channels-panel">
    <ProTable :table="table" row-key="id">
      <template #search>
        <el-form-item :label="$t('nasub.channels.supplier')">
          <el-input v-model="table.query.owner" clearable :placeholder="$t('nasub.keysAdmin.ownerPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="typ in types" :key="typ.value" :label="typ.name" :value="typ.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.lostChannels.source')">
          <!-- 「状态」筛选位在这里由失联来源取代：页面上全部行都是异常
               行，来源才是有意义的分面 -->
          <el-select v-model="table.query.source" clearable :placeholder="$t('nasub.lostChannels.sourcePh')">
            <el-option v-for="s in sources" :key="s.value" :label="$t(`nasub.lostChannels.${s.label}`)" :value="s.value" />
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

      <el-table-column :label="$t('nasub.channels.supplier')" prop="ownerName" min-width="90" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.uploadKeys.label')" prop="label" min-width="110" show-overflow-tooltip />
      <!-- 渠道名与站点分列成列：同批落在多个站点，靠站点分清彼此 -->
      <el-table-column :label="$t('nasub.uploadKeys.colChannelName')" prop="channelName" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">{{ row.channelName || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="85" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.uploadKeys.category')" prop="channelType" min-width="85" show-overflow-tooltip>
        <template #default="{ row }">{{ typeName(row.channelType) }}</template>
      </el-table-column>
      <!-- 意图与现状分立两列：失联页的「不一致」就是这两列不相等——
           复合单元格拆独立列，合并回一个开关会丢掉差异本身 -->
      <el-table-column :label="$t('nasub.lostChannels.colIntent')" prop="wantStatus" width="70">
        <template #default="{ row }">
          <el-tag v-if="row.wantStatus === 1" type="success" size="small">{{ $t('nasub.lostChannels.intentEnabled') }}</el-tag>
          <el-tag v-else type="info" size="small">{{ $t('nasub.lostChannels.intentDisabled') }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.lostChannels.colRemote')" prop="cachedStatus" width="90">
        <template #default="{ row }">
          <el-tag v-if="row.remoteDeleted" type="danger" size="small">{{ $t('nasub.lostChannels.remoteDeleted') }}</el-tag>
          <el-tag v-else-if="row.cachedStatus === 1" type="success" size="small">{{ $t('nasub.lostChannels.remoteEnabled') }}</el-tag>
          <el-tag v-else-if="row.cachedStatus === 2" type="warning" size="small">{{ $t('nasub.lostChannels.remoteManual') }}</el-tag>
          <el-tag v-else-if="row.cachedStatus === 3" type="danger" size="small">{{ $t('nasub.lostChannels.remoteAuto') }}</el-tag>
          <el-tag v-else type="info" size="small">{{ $t('nasub.lostChannels.remoteUnknown') }}</el-tag>
        </template>
      </el-table-column>
      <!-- 失联来源：一行只归一类（后端 CASE 短路），红=需人工、黄=自愈路上 -->
      <el-table-column :label="$t('nasub.lostChannels.colSource')" prop="lostSource" width="95">
        <template #default="{ row }">
          <el-tag :type="sourceMeta(row.lostSource).type" size="small">
            {{ $t(`nasub.lostChannels.${sourceMeta(row.lostSource).label}`) }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.lostChannels.colAttempts')" prop="attempts" width="55" />
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" min-width="150">
        <template #default="{ row }">
          <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colError')" prop="lastError" min-width="130" show-overflow-tooltip>
        <template #default="{ row }">
          <span :class="{ 'hint-danger': row.state === 'failed' }">{{ row.lastError || '—' }}</span>
        </template>
      </el-table-column>

      <template #empty>
        <div class="muted">{{ $t('nasub.lostChannels.empty') }}</div>
      </template>
    </ProTable>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import { useTable } from '@/composables'
import { listChannelTypes, listLostChannels, type ChannelTypeItem, type LostChannelSource } from '@/api/nasub'
import type { AdminLostChannelItem } from '@/api/nasub/adminLostChannels'

/**
 * 后台「失联渠道」面板（配置与运维目录）：本地意图与站点现状未收敛的
 * 渠道行——推送收敛管道的对账页，一切正常时应为空。搜索五条件：供应商/
 * 标签模糊、分类与失联来源精确（「状态」位由失联来源取代——页面上全部
 * 行都是异常行）、时间范围（渠道行 updated_at）；十一列清单（供应商/
 * 标签/渠道名/站点/分类/意图/站点现状/失联来源/重试/时间/最近错误）。
 * 只读：处置手段在渠道管理页（行级启停）与密钥管理页（撤下/重推）。
 * 与渠道管理页是两把同源的尺子——本页全部行都能在渠道管理页找到。
 */
defineOptions({ name: 'NaSubLostChannelsPanel' })

// 失联来源六类：红 = 需要人工（推送终态失败/站点已删/站点把它关了/
// 停了还在跑），黄 = 自愈路上（推送退避重试/变更未送达）
const sourceMap: Record<LostChannelSource, { label: string; type: 'danger' | 'warning' }> = {
  push_failed: { label: 'sourcePushFailed', type: 'danger' },
  push_retrying: { label: 'sourcePushRetrying', type: 'warning' },
  remote_deleted: { label: 'sourceRemoteDeleted', type: 'danger' },
  delivery_pending: { label: 'sourceDeliveryPending', type: 'warning' },
  site_disabled: { label: 'sourceSiteDisabled', type: 'danger' },
  still_enabled: { label: 'sourceStillEnabled', type: 'danger' }
}
const sources = Object.entries(sourceMap).map(([value, m]) => ({ value, label: m.label }))
const sourceMeta = (s: string) => sourceMap[s as LostChannelSource] ?? { label: 'remoteUnknown', type: 'info' as const }

// 分类过滤选项与列名映射（启用目录，与渠道管理面板同源）
const types = ref<ChannelTypeItem[]>([])
const typeName = (value: string) => types.value.find(typ => typ.value === value)?.name || value

onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = res.data ?? []
  } catch { /* 拦截器已上报 */ }
})

// ---- 失联渠道清单 ----
const table = useTable<AdminLostChannelItem, {
  source?: string; siteName?: string; channelType?: string
  label?: string; channelName?: string; owner?: string
  /** [起, 止] unix 秒字符串（value-format X）；空 = 不限 */
  timeRange?: [string, string] | null
}>({
  api: q => listLostChannels({
    source: q.source || undefined, siteName: q.siteName?.trim() || undefined,
    channelType: q.channelType || undefined, label: q.label?.trim() || undefined,
    channelName: q.channelName?.trim() || undefined, owner: q.owner?.trim() || undefined,
    start: q.timeRange?.[0] ? Number(q.timeRange[0]) : undefined,
    end: q.timeRange?.[1] ? Number(q.timeRange[1]) : undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({
    source: undefined, siteName: undefined, channelType: undefined,
    label: undefined, channelName: undefined, owner: undefined, timeRange: undefined
  })
})
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.hint-danger { color: var(--el-color-danger); }
</style>
