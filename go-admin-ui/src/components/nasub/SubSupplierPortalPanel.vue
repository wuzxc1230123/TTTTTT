<template>
  <div class="sub-portal-panel">
    <!-- 说明条：工作台口径——供应商自服务养名下子账号，各账各结 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.subSupplierPortal.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.subSupplierPortal.searchKeyword')">
              <el-input v-model="table.query.keyword" clearable :placeholder="$t('nasub.subSupplierPortal.keywordPh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.subSupplierPortal.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.subSupplierPortal.statusAll')">
                <el-option :label="$t('nasub.subSupplierPortal.statusEnabled')" value="2" />
                <el-option :label="$t('nasub.subSupplierPortal.statusDisabled')" value="1" />
              </el-select>
            </el-form-item>
            <!-- 创建时间窗：精确到秒。默认起 00:00:00、止 23:59:59；后端把 to 端
                 当闭区间末秒处理（+1s 补足 datetime(3) 毫秒） -->
            <el-form-item :label="$t('nasub.requestLogs.time')" class="is-wide">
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

          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.subSupplierPortal.addTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.subSupplierPortal.colUsername')" prop="username" min-width="140" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.username }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.subSupplierPortal.colNickName')" prop="nickName" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.nickName">{{ row.nickName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 角色恒为默认「子供应商」（创建不挑角色），列出来只为一眼可辨 -->
          <el-table-column :label="$t('nasub.subSupplierPortal.colRole')" prop="roleName" min-width="120">
            <template #default="{ row }">
              <span v-if="row.roleName">{{ row.roleName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用后登录链直接拒登 -->
          <el-table-column :label="$t('nasub.subSupplierPortal.colStatus')" prop="enabled" width="80">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.subSupplierPortal.colCreatedAt')" prop="createdAt" min-width="110">
            <template #default="{ row }">
              <DateCell :value="row.createdAt ? row.createdAt * 1000 : null" />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="primary" @click="openKeys(row)">{{ $t('nasub.keysPortal.manage') }}</el-button>
            <el-button link type="primary" @click="openLogs(row)">{{ $t('nasub.requestLogs.title') }}</el-button>
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.subSupplierPortal.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-dialog v-model="keysVisible" :title="`${$t('nasub.keysPortal.manage')} · ${keysSupplier?.username || ''}`" width="90%" append-to-body destroy-on-close>
      <SubSupplierKeysPanel v-if="keysVisible && keysSupplier" :key="keysSupplier.id" :supplier-id="keysSupplier.id" />
    </el-dialog>

    <el-dialog v-model="logsVisible" :title="`${$t('nasub.requestLogs.title')} · ${logsSupplier?.username || ''}`" width="90%" append-to-body destroy-on-close>
      <SubSupplierPortalLogsPanel v-if="logsVisible && logsSupplier" :key="logsSupplier.id" :supplier-id="logsSupplier.id" />
    </el-dialog>

    <!-- 创建弹窗：用户名/密码必填、昵称可选；角色固定「子供应商」、折扣
         分组继承自己——表单里没有这两样，就不给「可挑选」的错觉 -->
    <el-dialog
      v-model="addForm.visible"
      :title="$t('nasub.subSupplierPortal.addTitle')"
      width="520px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="addFormRef" :model="addForm" :rules="addRules" label-width="auto">
        <el-form-item :label="$t('nasub.subSupplierPortal.formUsername')" prop="username">
          <el-input v-model="addForm.username" clearable :maxlength="32" :placeholder="$t('nasub.subSupplierPortal.usernamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.subSupplierPortal.formNickName')" prop="nickName">
          <el-input v-model="addForm.nickName" clearable :maxlength="64" :placeholder="$t('nasub.subSupplierPortal.nickNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.subSupplierPortal.formPassword')" prop="password">
          <el-input
            v-model="addForm.password"
            type="password"
            show-password
            clearable
            :placeholder="$t('nasub.subSupplierPortal.passwordPh')"
          />
          <div class="form-hint">{{ $t('nasub.subSupplierPortal.passwordHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="addForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="adding" @click="submitAdd">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 编辑弹窗：用户名只读展示（登录身份不许动），昵称/密码可改；密码
         留空 = 不修改 -->
    <el-dialog
      v-model="form.visible"
      :title="$t('nasub.subSupplierPortal.editTitle')"
      width="520px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.subSupplierPortal.formUsername')" prop="username">
          <el-input v-model="form.username" disabled :maxlength="32" />
        </el-form-item>
        <el-form-item :label="$t('nasub.subSupplierPortal.formNickName')" prop="nickName">
          <el-input v-model="form.nickName" clearable :maxlength="64" :placeholder="$t('nasub.subSupplierPortal.nickNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.subSupplierPortal.formPassword')" prop="password">
          <el-input
            v-model="form.password"
            type="password"
            show-password
            clearable
            :placeholder="$t('nasub.subSupplierPortal.passwordKeepPh')"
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

import ProTable from '@/components/ProTable/index.vue'
import SubSupplierKeysPanel from '@/components/nasub/SubSupplierKeysPanel.vue'
import SubSupplierPortalLogsPanel from '@/components/nasub/SubSupplierPortalLogsPanel.vue'
import DateCell from '@/components/DateCell/index.vue'
import { useTable } from '@/composables'
import {
  listPortalSubSuppliers, createPortalSubSupplier, updatePortalSubSupplier,
  setPortalSubSupplierStatus, type SubSupplierItem
} from '@/api/nasub'

/**
 * 子供应商面板（工作台「渠道 · 子供应商」页）：供应商自服务发展名下子
 * 账号——创建（固定挂「子供应商」角色、折扣分组继承自己）/清单（只含
 * 自己创建的）/编辑（昵称/密码）/启停（停用即拒登）。子账号各账各结，
 * 登录后走它自己角色的工作台菜单（没有本页——子供应商不能再养子）。
 * 与管理端子供应商页共用后端 handler，范围本就按 create_by 收敛。
 */
defineOptions({ name: 'NaSubSubSupplierPortalPanel' })

const { t } = useI18n()

const table = useTable<SubSupplierItem, { keyword?: string; status?: string; createdRange?: string[] }>({
  api: q => listPortalSubSuppliers({
    keyword: q.keyword, status: q.status,
    createdFrom: q.createdRange?.[0], createdTo: q.createdRange?.[1],
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 状态筛选默认「启用」：进页面先看在用的子供应商
  defaultQuery: () => ({ keyword: undefined, status: '2', createdRange: undefined })
})

const logsVisible = ref(false)
const logsSupplier = ref<SubSupplierItem | null>(null)
function openLogs(row: SubSupplierItem) {
  logsSupplier.value = row
  logsVisible.value = true
}
const saving = ref(false)
const keysVisible = ref(false)
const keysSupplier = ref<SubSupplierItem | null>(null)
function openKeys(row: SubSupplierItem) {
  keysSupplier.value = row
  keysVisible.value = true
}
// 启停按行显示 busy：共享 saving 会把全部行的开关一起禁用，看不出哪行在忙
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 创建（弹窗：用户名/密码必填，昵称可选）----
const addFormRef = ref<FormInstance>()
const addForm = reactive({ visible: false, username: '', nickName: '', password: '' })
const adding = ref(false)
const addRules: FormRules = {
  username: [
    { required: true, message: () => t('nasub.subSupplierPortal.rules.usernameNeed'), trigger: 'blur' },
    { max: 32, message: () => t('nasub.subSupplierPortal.rules.usernameMax'), trigger: 'blur' }
  ],
  nickName: [
    { max: 64, message: () => t('nasub.subSupplierPortal.rules.nickNameMax'), trigger: 'blur' }
  ],
  password: [
    { required: true, message: () => t('nasub.subSupplierPortal.rules.passwordNeed'), trigger: 'blur' },
    {
      validator: (_rule, value: string, callback) => {
        if (value && (value.length < 6 || value.length > 64)) {
          callback(new Error(t('nasub.subSupplierPortal.rules.passwordRange')))
          return
        }
        callback()
      },
      trigger: 'blur'
    }
  ]
}

function openAdd() {
  addForm.username = ''
  addForm.nickName = ''
  addForm.password = ''
  addForm.visible = true
  addFormRef.value?.clearValidate()
}

async function submitAdd() {
  const valid = await addFormRef.value?.validate().catch(() => false)
  if (!valid) return
  adding.value = true
  try {
    await createPortalSubSupplier({
      username: addForm.username.trim(),
      nickName: addForm.nickName.trim() || undefined,
      password: addForm.password
    })
    ElMessage.success(t('nasub.subSupplierPortal.addedOk'))
    addForm.visible = false
    await table.getList()
  } finally {
    adding.value = false
  }
}

// ---- 编辑（弹窗：用户名只读回显，昵称/密码可改）----
const formRef = ref<FormInstance>()
const form = reactive<{ visible: boolean; id: number | null; username: string; nickName: string; password: string }>({
  visible: false, id: null, username: '', nickName: '', password: ''
})
// 密码留空 = 不修改；长度口径与后端一致
const rules: FormRules = {
  nickName: [
    { max: 64, message: () => t('nasub.subSupplierPortal.rules.nickNameMax'), trigger: 'blur' }
  ],
  password: [
    {
      validator: (_rule, value: string, callback) => {
        if (value && (value.length < 6 || value.length > 64)) {
          callback(new Error(t('nasub.subSupplierPortal.rules.passwordRange')))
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
    await updatePortalSubSupplier(form.id, { nickName: form.nickName.trim(), password: form.password || undefined })
    ElMessage.success(t('nasub.subSupplierPortal.editOk'))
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
    await setPortalSubSupplierStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.subSupplierPortal.enableOk' : 'nasub.subSupplierPortal.disableOk'))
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

.form-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--el-text-color-secondary);
}
</style>
