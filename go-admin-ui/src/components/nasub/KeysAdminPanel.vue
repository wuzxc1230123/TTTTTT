<template>
  <div class="keys-admin-panel">
    <!-- 说明条：全量视角与运维口径 -->
    <el-alert v-if="!ownerId" type="info" :closable="false" class="hint">{{ $t('nasub.keysAdmin.hint') }}</el-alert>

    <!-- 全部提交：一行一次提交，推进计数现查现算；提交人随行 -->
    <div v-if="!ownerId" class="list-head">
      <h3 class="list-title">{{ $t('nasub.keysAdmin.listTitle') }}</h3>
      <el-button link type="primary" @click="table.getList()">{{ $t('nasub.uploadKeys.refresh') }}</el-button>
    </div>
    <ProTable :table="table" row-key="submitId" :panels="!ownerId">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="!ownerId || includeChildren" :label="$t('nasub.keysAdmin.owner')">
          <el-input v-model="table.query.owner" clearable :placeholder="$t('nasub.keysAdmin.ownerPh')" />
        </el-form-item>
      </template>

      <el-table-column v-if="!ownerId" :label="$t('nasub.keysAdmin.owner')" prop="ownerName" min-width="100" show-overflow-tooltip fixed="left" />
      <!-- 标签即入口：点击打开明细弹窗（渠道行 + 请求日志），操作都在弹窗里 -->
      <el-table-column :label="$t('nasub.uploadKeys.colLabel')" prop="label" min-width="200" show-overflow-tooltip fixed="left">
        <template #default="{ row }">
          <el-button link type="primary" class="label-cell" @click="openChannels(row)">{{ row.label }}</el-button>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colType')" prop="channelType" min-width="120" show-overflow-tooltip>
        <template #default="{ row }">{{ typeName(row.channelType) }}</template>
      </el-table-column>
      <!-- 去向：一把密钥落成几个渠道任务（密钥数 / 渠道明细） -->
      <el-table-column :label="$t('nasub.keysAdmin.colWhere')" width="110" align="center">
        <template #default="{ row }">
          <div class="where-cell">
            <span>{{ row.keyCount }} {{ $t('nasub.keysAdmin.whereKeys') }}</span>
            <span class="muted sub-line">{{ row.tasks }} {{ $t('nasub.keysAdmin.whereChannels') }}</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.keysPortal.pushModels')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">{{ row.pushModels?.join(', ') || '—' }}</template>
      </el-table-column>
      <!-- 渠道消耗：名下渠道消耗的汇总（日志口径，与结算账单同源——60
           秒同步一轮，按站点折美元合计；聚批渠道的用量在日志里按渠道归
           属，不按行重复累计；日志保留 30 天，口径即近 30 天） -->
      <el-table-column :label="$t('nasub.uploadKeys.colChannelUsed')" prop="channelUsedUsd" width="120">
        <template #default="{ row }">
          <span class="usage-cell">${{ money(row.channelUsedUsd) }}</span>
        </template>
      </el-table-column>
      <!-- 时间：批次最后更新（密钥行与渠道子表行取大——推进/停启/换钥都算） -->
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" width="165">
        <template #default="{ row }">
          <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>

      <!-- 推进情况：待推 / 已建成 / 失败 三计数一枚单元格（现查现算） -->
      <el-table-column :label="$t('nasub.keysAdmin.colSituation')" min-width="170">
        <template #default="{ row }">
          <span class="situation-cell">
            <el-tag :type="row.pending > 0 ? 'warning' : 'info'" size="small" effect="plain">
              {{ $t('nasub.uploadKeys.colPending') }} {{ row.pending }}
            </el-tag>
            <el-tag :type="row.created > 0 ? 'success' : 'info'" size="small" effect="plain">
              {{ $t('nasub.uploadKeys.colCreated') }} {{ row.created }}
            </el-tag>
            <el-tag :type="row.failed > 0 ? 'danger' : 'info'" size="small" effect="plain">
              {{ $t('nasub.uploadKeys.colFailed') }} {{ row.failed }}
            </el-tag>
          </span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colStatus2')" prop="status" width="90">
        <template #default="{ row }">
          <el-switch v-permisaction="['nasub:adminkeys:status']" :model-value="row.status === 1" :loading="pendingRows.has(row.submitId)" :disabled="pendingRows.has(row.submitId)" @change="toggleStatus(row)" />
        </template>
      </el-table-column>

      <template #empty>
        <div class="muted">{{ $t('nasub.uploadKeys.listEmpty') }}</div>
      </template>
    </ProTable>

    <!-- 提交明细：渠道任务 + 请求日志两个 tab（共享弹窗，后台端点）。
         行级启停下发各站点（聚批摘钥/接回、独占渠道级），端点与渠道管理
         同款；权限沿用本页的停启按钮位 -->
    <SupplyChannelsDialog
      v-model:visible="channels.visible"
      :submit-id="channels.submitId"
      :label="channels.label"
      :fetch-channels="listAdminKeyChannels"
      :fetch-logs="listAdminKeyLogs"
      :test-channel="testAdminKeyChannel"
      :set-row-status="setAdminChannelStatus"
      :status-permisaction="['nasub:adminkeys:status']"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SupplyChannelsDialog from '@/components/nasub/SupplyChannelsDialog.vue'
import { money } from '@/utils/format'
import { useTable } from '@/composables'
import {
  listChannelTypes, listAdminSupplyKeys, listAdminKeyChannels, listAdminKeyLogs,
  testAdminKeyChannel, setAdminChannelStatus, setAdminKeyStatus,
  type ChannelTypeItem, type AdminSupplyKeyItem
} from '@/api/nasub'

/**
 * 后台「密钥管理」面板（配置与运维目录）：全部供应商的提交——一行一次
 * 提交，供应商/标签/分类/去向（密钥数→渠道数）/推进三计数/渠道消耗/最后
 * 更新时间七列说话；操作列不设，点标签开明细弹窗（渠道行 + 请求日志），
 * 行级启停在弹窗里按行下发站点（本地意图落库，落完当场推，未同步由对账
 * 轮续推）。可见性由菜单与按钮位（nasub:adminkeys:status）控制。
 */
defineOptions({ name: 'NaSubKeysAdminPanel' })
const props = defineProps<{ ownerId?: number; includeChildren?: boolean }>()

const { t } = useI18n()
const pendingRows = ref(new Set<string>())
async function toggleStatus(row: AdminSupplyKeyItem) {
  if (pendingRows.value.has(row.submitId)) return
  const enabled = row.status !== 1
  pendingRows.value.add(row.submitId)
  try {
    const results = await Promise.all((row.keyIds ?? []).map(id => setAdminKeyStatus(id, enabled)))
    if (results.every(r => r.data?.synced)) {
      ElMessage.success(t(enabled ? 'nasub.uploadKeys.enableSynced' : 'nasub.uploadKeys.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.syncPending', { msg: results.find(r => r.data?.message)?.data.message || '—' }))
    }
  } catch { /* Request interceptor reports errors. */ } finally {
    try { await table.getList() } finally { pendingRows.value.delete(row.submitId) }
  }
}

// 分类过滤选项与展示名（与工作台上传同源）：目录拉不到时退回原值
const types = ref<ChannelTypeItem[]>([])
onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = (res.data ?? []).filter(item => item.enabled)
  } catch { /* 拦截器已上报 */ }
})
const typeName = (value: string) => types.value.find(t => t.value === value)?.name ?? value

// ---- 全部提交清单 ----
const table = useTable<AdminSupplyKeyItem, { label?: string; channelType?: string; owner?: string }>({
  api: q => listAdminSupplyKeys({
    label: q.label || undefined, channelType: q.channelType || undefined,
    ownerId: props.ownerId, includeChildren: props.includeChildren || undefined,
    owner: props.ownerId && !props.includeChildren ? undefined : (q.owner?.trim() || undefined), pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  defaultQuery: () => ({ label: undefined, channelType: undefined, owner: undefined })
})

// ---- 提交明细弹窗（渠道行 + 请求日志；行级启停在弹窗内） ----
const channels = reactive({ visible: false, submitId: '', label: '' })

function openChannels(row: AdminSupplyKeyItem) {
  channels.submitId = row.submitId
  channels.label = row.label
  channels.visible = true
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

.label-cell { font-family: var(--el-font-family-mono, monospace); }

// 去向：密钥数一行、渠道数一行——两枚数字不挤在一格里
.where-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.4;

  .sub-line { font-size: 12px; }
}

// 推进情况：三枚计数横排，零值灰显不抢眼
.situation-cell {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
}

.usage-cell { font-family: var(--el-font-family-mono, monospace); }

</style>
