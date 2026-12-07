<template>
  <div class="broadcast-panel">
    <!-- 说明条：播报条的位置与节奏、停用即撤下 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.broadcast.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 布局与代理池页同构：搜索面板 + 工具栏走 ProTable 插槽 -->
        <ProTable :table="table" row-key="id" :actions-width="130">
          <template #search>
            <el-form-item :label="$t('nasub.broadcast.searchLabel')">
              <el-input v-model="table.query.keyword" clearable :placeholder="$t('nasub.broadcast.keywordPh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.broadcast.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.broadcast.statusAll')">
                <el-option :label="$t('nasub.broadcast.statusEnabled')" value="enabled" />
                <el-option :label="$t('nasub.broadcast.statusDisabled')" value="disabled" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.broadcast.addTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.broadcast.colTitle')" prop="title" min-width="220" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="title-cell">{{ row.title }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.broadcast.colContent')" prop="content" min-width="360" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.content" class="content-cell">{{ row.content }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用立即从播报条撤下，启用回到轮播队列原位 -->
          <el-table-column :label="$t('nasub.broadcast.colStatus')" width="90">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.broadcast.colCreatedAt')" min-width="160">
            <template #default="{ row }">{{ formatTime(row.createdAt) }}</template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
            <el-button link type="danger" @click="removeRow(row)">{{ $t('common.delete') }}</el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.broadcast.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 发布/修改共用弹窗：标题一个输入框、正文一段多行；超限由服务端
         拒（截断会静默改口径），前端 maxlength 只是提前挡一手 -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.broadcast.editTitle') : $t('nasub.broadcast.addTitle')"
      width="560px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.broadcast.colTitle')" prop="title">
          <el-input v-model="form.title" clearable :maxlength="64" show-word-limit :placeholder="$t('nasub.broadcast.titlePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.broadcast.colContent')" prop="content">
          <el-input
            v-model="form.content"
            type="textarea"
            :rows="3"
            :maxlength="255"
            show-word-limit
            :placeholder="$t('nasub.broadcast.contentPh')"
          />
          <div class="form-hint">{{ $t('nasub.broadcast.contentHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submit">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage, ElMessageBox } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { useBroadcastStore } from '@/stores/broadcast'
import { fmtMinute } from '@/utils/format'
import {
  listBroadcasts, addBroadcast, updateBroadcast, setBroadcastStatus, deleteBroadcast, type BroadcastItem
} from '@/api/nasub'

/**
 * 播报管理面板（/nasub/admin/broadcasts，配置与运维目录下）：发布/修改/
 * 启停/删除全站公告。状态列是开关——停用立即从导航栏播报条撤下；启停、
 * 发布与修改都会反映到 store，让布局里的播报条即时跟上（本页改完，回主
 * 工作区下一条刷新就是新文案）。
 */
defineOptions({ name: 'NaSubBroadcastPanel' })

const { t } = useI18n()
const broadcastStore = useBroadcastStore()

const formatTime = (sec?: number) => (sec ? fmtMinute(sec * 1000) : '—')

const table = useTable<BroadcastItem, { keyword?: string; status?: string }>({
  api: q => listBroadcasts({
    keyword: q.keyword, status: q.status, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 状态筛选默认「启用」：进页面先看在线的公告，历史停用条目按需再查
  defaultQuery: () => ({ keyword: undefined, status: 'enabled' })
})

const saving = ref(false)
// 启停按行显示 busy：共享 saving 曾把全部行的开关一起禁用，看不出哪行在忙。
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 发布 / 修改（共用弹窗）----
const formRef = ref<FormInstance>()
const form = reactive<{ visible: boolean; id: number | null; title: string; content: string }>({
  visible: false, id: null, title: '', content: ''
})
const rules: FormRules = {
  title: [
    { required: true, message: () => t('nasub.broadcast.rules.titleRequired'), trigger: 'blur' },
    { max: 64, message: () => t('nasub.broadcast.rules.titleMax'), trigger: 'blur' }
  ],
  content: [
    { max: 255, message: () => t('nasub.broadcast.rules.contentMax'), trigger: 'blur' }
  ]
}

function openAdd() {
  form.id = null
  form.title = ''
  form.content = ''
  form.visible = true
  formRef.value?.clearValidate()
}

function openEdit(row: BroadcastItem) {
  form.id = row.id
  form.title = row.title
  form.content = row.content || ''
  form.visible = true
  formRef.value?.clearValidate()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  saving.value = true
  try {
    const data = { title: form.title.trim(), content: form.content.trim() }
    if (form.id) {
      await updateBroadcast(form.id, data)
    } else {
      await addBroadcast(data)
    }
    ElMessage.success(t('nasub.broadcast.saveOk'))
    form.visible = false
    await table.getList()
    // 播报条即时跟上
    void broadcastStore.fetchActive()
  } finally {
    saving.value = false
  }
}

// ---- 启停：失败回滚开关（响应已被拦截器上报，这里只还原状态）----
async function toggleStatus(row: BroadcastItem) {
  pendingRows.value.add(row.id)
  try {
    await setBroadcastStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.broadcast.enableOk' : 'nasub.broadcast.disableOk'))
    await table.getList()
    void broadcastStore.fetchActive()
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.id)
  }
}

// ---- 删除：先确认再删；播报条下一轮取用即不再出现 ----
function removeRow(row: BroadcastItem) {
  ElMessageBox.confirm(t('nasub.broadcast.deleteConfirm', { title: row.title }), {
    confirmButtonText: t('common.dialogConfirm'),
    cancelButtonText: t('common.dialogCancel'),
    type: 'warning'
  }).then(async() => {
    try {
      await deleteBroadcast(row.id)
      ElMessage.success(t('nasub.broadcast.deleteOk'))
    } finally {
      await table.getList()
      void broadcastStore.fetchActive()
    }
  }).catch(() => {})
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}

.muted { color: var(--el-text-color-secondary); }

.title-cell { font-weight: 600; }

.content-cell { color: var(--el-color-danger); }
</style>
