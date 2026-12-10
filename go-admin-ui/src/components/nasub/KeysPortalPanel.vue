<template>
  <div class="keys-portal-panel">
    <!-- 说明条：家族口径与运维口径 -->
    <el-alert v-if="!supplierId" type="info" :closable="false" class="hint">{{ $t('nasub.keysPortal.hint') }}</el-alert>

    <!-- 家族提交：一行一次提交，推进计数现查现算；提交人随行 -->
    <div v-if="!supplierId" class="list-head">
      <h3 class="list-title">{{ $t('nasub.keysPortal.listTitle') }}</h3>
      <el-button link type="primary" @click="table.getList()">{{ $t('nasub.uploadKeys.refresh') }}</el-button>
    </div>
    <ProTable :table="table" row-key="submitId" :panels="!supplierId">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="!supplierId" :label="$t('nasub.keysPortal.supplier')">
          <el-input v-model="table.query.supplier" clearable :placeholder="$t('nasub.keysPortal.supplierPh')" />
        </el-form-item>
      </template>

      <el-table-column v-if="!supplierId" :label="$t('nasub.keysPortal.supplier')" prop="ownerName" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">
          {{ row.ownerName }}
          <el-tag v-if="row.ownerIsSubSupplier" size="small" type="info">{{ $t('nasub.keysPortal.subSupplier') }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colLabel')" prop="label" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <span class="label-cell">{{ row.label }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colType')" prop="channelType" min-width="120" />
      <el-table-column :label="$t('nasub.keysPortal.pushModels')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">{{ row.pushModels?.join(', ') || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colChannelUsed')" prop="channelUsedUsd" min-width="120">
        <template #default="{ row }">${{ money(row.channelUsedUsd) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" min-width="160">
        <template #default="{ row }"><DateCell :value="(row.updatedAt || row.createdAt) * 1000 || null" /></template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colStatus2')" prop="status" width="90">
        <template #default="{ row }">
          <el-switch :model-value="row.status === 1" :loading="pendingRows.has(row.submitId)" :disabled="pendingRows.has(row.submitId)" @change="toggleStatus(row)" />
        </template>
      </el-table-column>
      <template #actions="{ row }">
        <el-button link type="primary" @click="openChannels(row)">{{ $t('nasub.uploadKeys.viewChannels') }}</el-button>
      </template>
    </ProTable>
    <SupplyChannelsDialog v-model:visible="channels.visible" :submit-id="channels.submitId" :label="channels.label" :fetch-channels="listKeyChannels" :fetch-logs="listKeyLogs" :test-channel="testKeyChannel" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SupplyChannelsDialog from '@/components/nasub/SupplyChannelsDialog.vue'
import { useTable } from '@/composables'
import { money } from '@/utils/format'
import {
  listSupplyKeyOptions, listSupplyKeys, listKeyChannels, listKeyLogs,
  setKeyStatus, testKeyChannel, type SupplyKeyItem, type SupplyKeyUploadOption
} from '@/api/nasub'

defineOptions({ name: 'NaSubKeysPortalPanel' })
const props = defineProps<{ supplierId?: number }>()
const { t } = useI18n()
const types = ref<SupplyKeyUploadOption[]>([])
onMounted(async() => {
  try {
    types.value = (await listSupplyKeyOptions()).data ?? []
  } catch { /* Request interceptor reports errors. */ }
})
const table = useTable<SupplyKeyItem, { label?: string; channelType?: string; supplier?: string }>({
  api: q => listSupplyKeys({
    label: q.label || undefined, channelType: q.channelType || undefined,
    supplier: props.supplierId ? undefined : (q.supplier?.trim() || undefined),
    owner: props.supplierId, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  defaultQuery: () => ({ label: undefined, channelType: undefined, supplier: undefined })
})
const channels = reactive({ visible: false, submitId: '', label: '' })
function openChannels(row: SupplyKeyItem) {
  channels.submitId = row.submitId
  channels.label = row.label
  channels.visible = true
}
const pendingRows = ref(new Set<string>())
async function toggleStatus(row: SupplyKeyItem) {
  if (pendingRows.value.has(row.submitId)) return
  const enabled = row.status !== 1
  pendingRows.value.add(row.submitId)
  try {
    const results = await Promise.all((row.keyIds ?? []).map(id => setKeyStatus(id, enabled)))
    if (results.every(r => r.data?.synced)) {
      ElMessage.success(t(enabled ? 'nasub.uploadKeys.enableSynced' : 'nasub.uploadKeys.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.syncPending', { msg: results.find(r => r.data?.message)?.data.message || '—' }))
    }
  } catch { /* Refresh reconciles partially completed batch updates. */ } finally {
    try { await table.getList() } finally { pendingRows.value.delete(row.submitId) }
  }
}
</script>

<style scoped>
.hint { margin-bottom: 12px; }
.list-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.list-title { margin: 0; font-size: 15px; }
.label-cell { font-family: monospace; }
</style>
