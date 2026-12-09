<template>
  <div class="keys-portal-panel">
    <!-- 说明条：家族口径与运维口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.keysPortal.hint') }}</el-alert>

    <!-- 家族提交：一行一次提交，推进计数现查现算；提交人随行 -->
    <div class="list-head">
      <h3 class="list-title">{{ $t('nasub.keysPortal.listTitle') }}</h3>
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
        <el-form-item v-if="family.length > 1" :label="$t('nasub.keysPortal.owner')">
          <el-select v-model="ownerSel" clearable :placeholder="$t('nasub.keysPortal.ownerAll')" @change="table.search()">
            <el-option v-for="m in family" :key="m.userId" :label="m.username" :value="m.userId" />
          </el-select>
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.keysPortal.owner')" prop="ownerName" min-width="100" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.uploadKeys.colLabel')" prop="label" min-width="200" show-overflow-tooltip>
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
            :active-value="1"
            :inactive-value="2"
            :disabled="rowBusy(row.submitId)"
            @change="toggleStatus(row)"
          />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colUsage')" min-width="200">
        <template #default="{ row }">
          <span v-if="row.logCount > 0" class="usage-cell">
            {{ $t('nasub.uploadKeys.usageNote', { logs: row.logCount, prompt: row.usedPromptTokens, completion: row.usedCompletionTokens, quota: row.usedQuota }) }}
          </span>
          <span v-else class="muted">—</span>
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
              <el-dropdown-item command="repush">
                {{ $t('nasub.uploadKeys.repushConfig') }}
              </el-dropdown-item>
              <el-dropdown-item command="offline" divided>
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

    <!-- 提交明细：渠道任务 + 请求日志两个 tab（共享弹窗，工作台端点） -->
    <SupplyChannelsDialog
      v-model:visible="channels.visible"
      :submit-id="channels.submitId"
      :label="channels.label"
      :fetch-channels="listKeyChannels"
      :fetch-logs="listKeyLogs"
      :test-channel="testKeyChannel"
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
import { useTable } from '@/composables'
import {
  listChannelTypes,
  listSupplyKeys, listKeyChannels, listKeyLogs,
  setKeyStatus, offlineKey, repushKeyConfig, testKeyChannel,
  listPortalFamily, type ChannelTypeItem, type FamilyMember, type SupplyKeyItem
} from '@/api/nasub'

/**
 * 工作台「密钥管理」面板（渠道目录）：家族的提交——供应商（Level 1）=
 * 自己 + 名下子供应商，子供应商 = 仅自己（可见集服务端写死）；提交人随
 * 行，家族不止一人时可按提交人收窄。运维（停启/撤下/重推）语义与上传密
 * 钥页一致：本地意图落库、对账轮异步下发站点；渠道明细与请求日志走共享
 * 弹窗，端点用工作台面。按钮不挂权限位——工作台页的可用面由菜单与
 * WorkbenchGuard 决定。
 */
defineOptions({ name: 'NaSubKeysPortalPanel' })

const { t } = useI18n()

// 分类过滤选项：启用目录（与上传密钥页同源）
const types = ref<ChannelTypeItem[]>([])
onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = (res.data ?? []).filter(item => item.enabled)
  } catch { /* 拦截器已上报 */ }
})

// 提交人筛选项：家族成员（自己 + 名下子供应商）——子供应商的家族只有
// 自己一人，筛选项随之隐藏。
const family = ref<FamilyMember[]>([])
const ownerSel = ref<number>()
onMounted(async() => {
  try {
    const res = await listPortalFamily()
    family.value = res.data ?? []
  } catch { /* 拦截器已上报；筛选项缺席不拦页面 */ }
})

// ---- 家族提交清单 ----
const table = useTable<SupplyKeyItem, { label?: string; channelType?: string }>({
  api: q => listSupplyKeys({
    label: q.label || undefined, channelType: q.channelType || undefined,
    owner: ownerSel.value || undefined, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  defaultQuery: () => ({ label: undefined, channelType: undefined })
})

// ---- 提交明细弹窗 ----
const channels = reactive({ visible: false, submitId: '', label: '' })

function openChannels(row: SupplyKeyItem) {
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
async function toggleStatus(row: SupplyKeyItem) {
  const enabled = row.status === 1
  pendingRows.value.add(row.submitId)
  try {
    const results = await Promise.all((row.keyIds ?? []).map(id => setKeyStatus(id, enabled)))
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

async function rowCommand(cmd: string, row: SupplyKeyItem) {
  if (cmd === 'repush') {
    pendingRows.value.add(row.submitId)
    try {
      await Promise.all((row.keyIds ?? []).map(id => repushKeyConfig(id)))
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
      await Promise.all((row.keyIds ?? []).map(id => offlineKey(id)))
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
