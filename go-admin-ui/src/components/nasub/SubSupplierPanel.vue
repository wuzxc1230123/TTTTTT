<template>
  <div class="sub-account-panel">
    <!-- 说明条：子供应商的登录语义与清单口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.subSupplier.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.subSupplier.searchKeyword')">
              <el-input v-model="table.query.keyword" clearable :placeholder="$t('nasub.subSupplier.keywordPh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.subSupplier.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.subSupplier.statusAll')">
                <el-option :label="$t('nasub.subSupplier.statusEnabled')" value="2" />
                <el-option :label="$t('nasub.subSupplier.statusDisabled')" value="1" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.requestLogs.time')" class="is-wide">
              <!-- 精确到秒：默认起 00:00:00、止 23:59:59，后端 to 端按闭区间末秒（+1s）处理 -->
              <el-date-picker
                v-model="table.query.createdRange"
                type="datetimerange"
                value-format="X"
                :default-time="[new Date(2000, 0, 1, 0, 0, 0), new Date(2000, 0, 1, 23, 59, 59)]"
                clearable
                @change="table.search()"
              />
            </el-form-item>
          </template>

          <el-table-column :label="$t('nasub.subSupplier.colUsername')" prop="username" min-width="140" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.username }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.subSupplier.colNickName')" prop="nickName" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.nickName">{{ row.nickName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 归属列：谁建的这行（create_by → 用户名）——全量清单里指认家的把手；
               建行人已删或 create_by 缺行为「—」 -->
          <el-table-column :label="$t('nasub.subSupplier.colCreator')" prop="creatorUsername" min-width="120" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.creatorUsername">{{ row.creatorUsername }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 角色恒为默认「子供应商」（创建不挑角色），列出来只为一眼可辨 -->
          <el-table-column :label="$t('nasub.subSupplier.colRole')" prop="roleName" min-width="120">
            <template #default="{ row }">
              <span v-if="row.roleName">{{ row.roleName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用后登录链直接拒登 -->
          <el-table-column :label="$t('nasub.subSupplier.colStatus')" prop="enabled" width="80">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.subSupplier.colCreatedAt')" prop="createdAt" min-width="110">
            <template #default="{ row }">
              <DateCell :value="row.createdAt ? row.createdAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="primary" @click="openKeys(row)">{{ $t('nasub.keysPortal.manage') }}</el-button>
            <el-button link type="primary" @click="openLogs(row)">{{ $t('nasub.requestLogs.title') }}</el-button>
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.subSupplier.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-dialog v-model="keys.visible" :title="`${$t('nasub.keysPortal.manage')} · ${keys.row?.username || ''}`" width="90%" append-to-body destroy-on-close>
      <SubSupplierAdminKeysPanel v-if="keys.visible && keys.row" :key="keys.row.id" :owner-id="keys.row.id" />
    </el-dialog>

    <el-dialog v-model="logs.visible" :title="`${$t('nasub.requestLogs.title')} · ${logs.row?.username || ''}`" width="90%" append-to-body destroy-on-close>
      <AdminRequestLogsPanel v-if="logs.visible && logs.row" :key="logs.row.id" :owner-id="logs.row.id" />
    </el-dialog>

    <!-- 编辑弹窗：昵称/密码（创建端点已下线，表单只剩编辑态；用户名只读
         展示，密码留空 = 不修改） -->
    <el-dialog
      v-model="form.visible"
      :title="$t('nasub.subSupplier.editTitle')"
      width="520px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.subSupplier.formUsername')" prop="username">
          <el-input v-model="form.username" disabled :maxlength="32" />
        </el-form-item>
        <el-form-item :label="$t('nasub.subSupplier.formNickName')" prop="nickName">
          <el-input v-model="form.nickName" clearable :maxlength="64" :placeholder="$t('nasub.subSupplier.nickNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.subSupplier.formPassword')" prop="password">
          <el-input
            v-model="form.password"
            type="password"
            show-password
            clearable
            :placeholder="$t('nasub.subSupplier.passwordKeepPh')"
          />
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
import { ElMessage } from 'element-plus'

import SubSupplierAdminKeysPanel from '@/components/nasub/SubSupplierAdminKeysPanel.vue'
import ProTable from '@/components/ProTable/index.vue'
import AdminRequestLogsPanel from '@/components/nasub/AdminRequestLogsPanel.vue'
import DateCell from '@/components/DateCell/index.vue'
import { useTable } from '@/composables'
import {
  listSubSuppliers, updateSubSupplier, setSubSupplierStatus, type SubSupplierItem
} from '@/api/nasub'

/**
 * 子供应商管理面板（/nasub/admin/sub-suppliers，配置与运维目录下）：全量
 * 口径——**所有人的**子供应商都列（供应商在工作台「渠道 · 子供应商」页
 * 建的名下账号全在这里），创建者一列标归属；编辑/启停同样覆盖全量（谁建
 * 的都管），停用即登录链拒登。创建入口不在这页（工作台自建，管理端不代
 * 建）；编辑只管昵称与密码（留空不改），用户名是登录身份、角色是页面口
 * 径，都不许动。
 */
defineOptions({ name: 'NaSubSubSupplierPanel' })

const { t } = useI18n()

const table = useTable<SubSupplierItem, { keyword?: string; status?: string; createdRange?: string[] }>({
  api: q => listSubSuppliers({
    keyword: q.keyword, status: q.status, createdFrom: q.createdRange?.[0], createdTo: q.createdRange?.[1], pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 状态筛选默认「启用」：进页面先看在用的子供应商
  defaultQuery: () => ({ keyword: undefined, status: '2' })
})

const logs = reactive<{ visible: boolean; row: SubSupplierItem | null }>({ visible: false, row: null })
function openLogs(row: SubSupplierItem) {
  logs.row = row
  logs.visible = true
}
const keys = reactive<{ visible: boolean; row: SubSupplierItem | null }>({ visible: false, row: null })
function openKeys(row: SubSupplierItem) {
  keys.row = row
  keys.visible = true
}
const saving = ref(false)
// 启停按行显示 busy：共享 saving 会把全部行的开关一起禁用，看不出哪行在忙
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 编辑（弹窗：用户名只读回显，昵称/密码可改）----
const formRef = ref<FormInstance>()
const form = reactive<{ visible: boolean; id: number | null; username: string; nickName: string; password: string }>({
  visible: false, id: null, username: '', nickName: '', password: ''
})
// 密码留空 = 不修改；长度口径与后端一致
const rules: FormRules = {
  nickName: [
    { max: 64, message: () => t('nasub.subSupplier.rules.nickNameMax'), trigger: 'blur' }
  ],
  password: [
    {
      validator: (_rule, value: string, callback) => {
        if (value && (value.length < 6 || value.length > 64)) {
          callback(new Error(t('nasub.subSupplier.rules.passwordRange')))
          return
        }
        callback()
      },
      trigger: 'blur'
    }
  ]
}

function openEdit(row: SubSupplierItem) {
  form.id = row.id
  form.username = row.username
  form.nickName = row.nickName || ''
  form.password = ''
  form.visible = true
  formRef.value?.clearValidate()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid || !form.id) return
  saving.value = true
  try {
    await updateSubSupplier(form.id, { nickName: form.nickName.trim(), password: form.password || undefined })
    ElMessage.success(t('nasub.subSupplier.editOk'))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
}

// ---- 启停：切换即保存（失败回滚；响应已被拦截器上报，这里只还原状态）----
async function toggleStatus(row: SubSupplierItem) {
  pendingRows.value.add(row.id)
  try {
    await setSubSupplierStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.subSupplier.enableOk' : 'nasub.subSupplier.disableOk'))
    await table.getList()
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.id)
  }
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.name-cell { font-weight: 600; }
</style>
