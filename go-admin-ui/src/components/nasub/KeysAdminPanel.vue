<template>
  <div class="keys-admin-panel">
    <!-- 说明条：全量视角与运维口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.keysAdmin.hint') }}</el-alert>

    <!-- 全部提交：一行一次提交，推进计数现查现算；提交人随行 -->
    <div class="list-head">
      <h3 class="list-title">{{ $t('nasub.keysAdmin.listTitle') }}</h3>
      <el-button link type="primary" @click="table.getList()">{{ $t('nasub.uploadKeys.refresh') }}</el-button>
    </div>
    <ProTable :table="table" row-key="submitId" :actions-width="110">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.keysAdmin.owner')">
          <el-input v-model="table.query.owner" clearable :placeholder="$t('nasub.keysAdmin.ownerPh')" />
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.keysAdmin.owner')" prop="ownerName" min-width="100" show-overflow-tooltip fixed="left" />
      <el-table-column :label="$t('nasub.uploadKeys.colLabel')" prop="label" min-width="200" show-overflow-tooltip fixed="left">
        <template #default="{ row }">
          <span class="label-cell">{{ row.label }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colType')" prop="channelType" width="140" />
      <el-table-column :label="$t('nasub.uploadKeys.colKeys')" prop="keyCount" width="80" />
      <el-table-column :label="$t('nasub.uploadKeys.colTasks')" prop="tasks" width="80" />
      <el-table-column :label="$t('nasub.uploadKeys.colPending')" prop="pending" width="80">
        <template #default="{ row }">
          <el-tag v-if="row.pending > 0" type="warning" size="small">{{ row.pending }}</el-tag>
          <span v-else class="muted">0</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colCreated')" prop="created" width="80">
        <template #default="{ row }">
          <el-tag v-if="row.created > 0" type="success" size="small">{{ row.created }}</el-tag>
          <span v-else class="muted">0</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colFailed')" prop="failed" width="80">
        <template #default="{ row }">
          <el-tag v-if="row.failed > 0" type="danger" size="small">{{ row.failed }}</el-tag>
          <span v-else class="muted">0</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colStatus2')" prop="status" width="90">
        <template #default="{ row }">
          <el-switch
            v-model="row.status"
            v-permisaction="['nasub:adminkeys:status']"
            :active-value="1"
            :inactive-value="2"
            :disabled="rowBusy(row.submitId)"
            @change="toggleStatus(row)"
          />
        </template>
      </el-table-column>
      <!-- 渠道消耗：名下渠道消耗的汇总（日志口径，与结算账单同源——60
           秒同步一轮，按站点折美元合计；聚批渠道的用量在日志里按渠道归
           属，不按行重复累计；日志保留 30 天，口径即近 30 天） -->
      <el-table-column :label="$t('nasub.uploadKeys.colChannelUsed')" prop="channelUsedUsd" width="120">
        <template #default="{ row }">
          <span class="usage-cell">${{ money(row.channelUsedUsd) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="createdAt" width="160">
        <template #default="{ row }">
          <DateCell :value="row.createdAt ? row.createdAt * 1000 : null" />
          <div v-if="row.keyUpdatedAt > 0" class="key-updated">{{ $t('nasub.uploadKeys.keyUpdatedNote') }}</div>
        </template>
      </el-table-column>

      <template #actions="{ row }">
        <el-button link type="primary" @click="openChannels(row)">{{ $t('nasub.uploadKeys.viewChannels') }}</el-button>
        <el-dropdown trigger="click" @command="(cmd: unknown) => rowCommand(String(cmd), row)">
          <el-button link type="primary">{{ $t('nasub.uploadKeys.moreActions') }}</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item v-permisaction="['nasub:adminkeys:repush']" command="repush">
                {{ $t('nasub.uploadKeys.repushConfig') }}
              </el-dropdown-item>
              <el-dropdown-item v-permisaction="['nasub:adminkeys:offline']" command="offline" divided>
                <span class="hint-danger">{{ $t('nasub.uploadKeys.offline') }}</span>
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </template>

      <template #empty>
        <div class="muted">{{ $t('nasub.uploadKeys.listEmpty') }}</div>
      </template>
    </ProTable>

    <!-- 提交明细：渠道任务 + 请求日志两个 tab（共享弹窗，后台端点） -->
    <SupplyChannelsDialog
      v-model:visible="channels.visible"
      :submit-id="channels.submitId"
      :label="channels.label"
      :fetch-channels="listAdminKeyChannels"
      :fetch-logs="listAdminKeyLogs"
      :test-channel="testAdminKeyChannel"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SupplyChannelsDialog from '@/components/nasub/SupplyChannelsDialog.vue'
import { money } from '@/utils/format'
import { useTable } from '@/composables'
import {
  listChannelTypes,
  listAdminSupplyKeys, listAdminKeyChannels, listAdminKeyLogs,
  setAdminKeyStatus, offlineAdminKey, repushAdminKeyConfig, testAdminKeyChannel,
  type ChannelTypeItem, type AdminSupplyKeyItem
} from '@/api/nasub'

/**
 * 后台「密钥管理」面板（配置与运维目录）：全部供应商的提交——按提交聚合
 * 的推进计数与用量，提交人随行；运维（停启/撤下/重推）语义与工作台一致，
 * 本地意图落库、对账轮异步下发站点。渠道明细与请求日志走共享弹窗，端点
 * 换后台面。可见性由菜单与按钮位（nasub:adminkeys:*）控制。
 */
defineOptions({ name: 'NaSubKeysAdminPanel' })

const { t } = useI18n()

// 分类过滤选项：启用目录（与工作台上传同源）
const types = ref<ChannelTypeItem[]>([])
onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = (res.data ?? []).filter(item => item.enabled)
  } catch { /* 拦截器已上报 */ }
})

// ---- 全部提交清单 ----
const table = useTable<AdminSupplyKeyItem, { label?: string; channelType?: string; owner?: string }>({
  api: q => listAdminSupplyKeys({
    label: q.label || undefined, channelType: q.channelType || undefined,
    owner: q.owner || undefined, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  defaultQuery: () => ({ label: undefined, channelType: undefined, owner: undefined })
})

// ---- 提交明细弹窗 ----
const channels = reactive({ visible: false, submitId: '', label: '' })

function openChannels(row: AdminSupplyKeyItem) {
  channels.submitId = row.submitId
  channels.label = row.label
  channels.visible = true
}

// ---- 运维：停启/撤下/重推按提交下发（本批每把密钥逐把调用），busy 挂行 ----
const pendingRows = ref<Set<string>>(new Set())
const rowBusy = (submitId: string) => pendingRows.value.has(submitId)

// 批内逐把下发（每把各自当场同步到各站点）：全部 synced 才报「已同步到
// 站点」，否则如实报未同步原因（意图已保存，对账轮续推）；请求失败回滚
// 开关（拦截器已上报）
async function toggleStatus(row: AdminSupplyKeyItem) {
  const enabled = row.status === 1
  pendingRows.value.add(row.submitId)
  try {
    const results = await Promise.all((row.keyIds ?? []).map(id => setAdminKeyStatus(id, enabled)))
    const note = results.map(r => r.data?.message).filter(Boolean)[0]
    if (results.every(r => r.data?.synced)) {
      ElMessage.success(t(enabled ? 'nasub.uploadKeys.enableSynced' : 'nasub.uploadKeys.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.syncPending', { msg: note || '—' }))
    }
    await table.getList()
  } catch {
    row.status = enabled ? 2 : 1 // rollback on failure (error reported upstream)
  } finally {
    pendingRows.value.delete(row.submitId)
  }
}

async function rowCommand(cmd: string, row: AdminSupplyKeyItem) {
  if (cmd === 'repush') {
    pendingRows.value.add(row.submitId)
    try {
      await Promise.all((row.keyIds ?? []).map(id => repushAdminKeyConfig(id)))
      ElMessage.success(t('nasub.uploadKeys.repushOk'))
    } finally {
      pendingRows.value.delete(row.submitId)
    }
    return
  }
  if (cmd === 'offline') {
    try {
      await ElMessageBox.confirm(
        t('nasub.uploadKeys.offlineConfirm', { keys: row.keyCount }),
        t('nasub.uploadKeys.offline'),
        { type: 'warning', confirmButtonText: t('common.dialogConfirm'), cancelButtonText: t('common.dialogCancel') }
      )
    } catch {
      return
    }
    pendingRows.value.add(row.submitId)
    try {
      await Promise.all((row.keyIds ?? []).map(id => offlineAdminKey(id)))
      ElMessage.success(t('nasub.uploadKeys.offlineOk'))
      await table.getList()
    } finally {
      pendingRows.value.delete(row.submitId)
    }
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

.label-cell { font-family: var(--el-font-family-mono, monospace); }

.hint-danger { color: var(--el-color-danger); }
</style>
