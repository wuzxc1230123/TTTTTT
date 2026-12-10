<template>
  <div class="supplier-panel">
    <!-- 说明条：供应商的登录语义、分组绑定与清单口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.supplier.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.supplier.searchKeyword')">
              <el-input v-model="table.query.keyword" clearable :placeholder="$t('nasub.supplier.keywordPh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.supplier.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.supplier.statusAll')">
                <el-option :label="$t('nasub.supplier.statusEnabled')" value="2" />
                <el-option :label="$t('nasub.supplier.statusDisabled')" value="1" />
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

          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.supplier.addTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.supplier.colUsername')" prop="username" min-width="140" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.username }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.supplier.colNickName')" prop="nickName" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.nickName">{{ row.nickName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 角色恒为默认「供应商」（创建不挑角色），列出来只为一眼可辨 -->
          <el-table-column :label="$t('nasub.supplier.colRole')" prop="roleName" min-width="120">
            <template #default="{ row }">
              <span v-if="row.roleName">{{ row.roleName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 折扣分组：创建时必选的绑定；组名服务端解析，停用组照实名展示 -->
          <el-table-column :label="$t('nasub.supplier.colGroup')" prop="discountGroupName" min-width="140" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="row.discountGroupName">{{ row.discountGroupName }}</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用后登录链直接拒登 -->
          <el-table-column :label="$t('nasub.supplier.colStatus')" prop="enabled" width="80">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.supplier.colCreatedAt')" prop="createdAt" min-width="110">
            <template #default="{ row }">
              <DateCell :value="row.createdAt ? row.createdAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="primary" @click="openKeys(row)">{{ $t('nasub.keysPortal.manage') }}</el-button>
            <el-button link type="primary" @click="openLogs(row)">{{ $t('nasub.requestLogs.title') }}</el-button>
            <el-button link type="primary" @click="openSettle(row)">{{ $t('nasub.supplier.settle') }}</el-button>
            <el-button link type="primary" @click="openRecords(row)">
              {{ $t('nasub.supplier.settleOrders') }}
            </el-button>
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.supplier.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-dialog v-model="keys.visible" :title="`${$t('nasub.keysPortal.manage')} · ${keys.row?.username || ''}`" width="90%" append-to-body destroy-on-close>
      <SupplierKeysPanel v-if="keys.visible && keys.row" :key="keys.row.id" :owner-id="keys.row.id" />
    </el-dialog>

    <el-dialog v-model="logs.visible" :title="`${$t('nasub.requestLogs.title')} · ${logs.row?.username || ''}`" width="90%" append-to-body destroy-on-close>
      <AdminRequestLogsPanel v-if="logs.visible && logs.row" :key="logs.row.id" :owner-id="logs.row.id" include-children />
    </el-dialog>

    <!-- 添加/编辑共用弹窗：用户名/昵称/密码/折扣分组；角色由服务端固定为
         默认「供应商」，表单里没有角色位。编辑时用户名不可改（登录身份），
         密码留空 = 不修改；折扣分组创建必选、编辑可换（停用组置灰可选） -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.supplier.editTitle') : $t('nasub.supplier.addTitle')"
      width="520px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.supplier.formUsername')" prop="username">
          <el-input
            v-model="form.username"
            clearable
            :disabled="!!form.id"
            :maxlength="32"
            :placeholder="$t('nasub.supplier.usernamePh')"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.supplier.formNickName')" prop="nickName">
          <el-input v-model="form.nickName" clearable :maxlength="64" :placeholder="$t('nasub.supplier.nickNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.supplier.formPassword')" prop="password">
          <el-input
            v-model="form.password"
            type="password"
            show-password
            clearable
            :placeholder="form.id ? $t('nasub.supplier.passwordKeepPh') : $t('nasub.supplier.passwordPh')"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.supplier.formGroup')" prop="discountGroupId">
          <el-select
            v-model="form.discountGroupId"
            clearable
            filterable
            :loading="groupsLoading"
            :placeholder="$t('nasub.supplier.groupPh')"
            class="group-select"
          >
            <el-option
              v-for="g in groups"
              :key="g.id"
              :label="g.name"
              :value="g.id"
              :disabled="!g.enabled"
            />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submit">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 结算：该供应商的日账单（按天按模型自动出账，只读；明细在弹窗里展开）
         与结算记录：两入口各自独立弹窗（结算勾账单落单；结算记录列已落的单） -->
    <SupplierSettleDialog v-model:visible="settle.visible" :supplier="settle.row" />
    <SupplierSettlementRecordsDialog v-model:visible="records.visible" :supplier="records.row" />
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import SupplierKeysPanel from '@/components/nasub/SupplierKeysPanel.vue'
import AdminRequestLogsPanel from '@/components/nasub/AdminRequestLogsPanel.vue'
import DateCell from '@/components/DateCell/index.vue'
import SupplierSettleDialog from '@/components/nasub/SupplierSettleDialog.vue'
import SupplierSettlementRecordsDialog from '@/components/nasub/SupplierSettlementRecordsDialog.vue'
import { useTable } from '@/composables'
import {
  listSuppliers, addSupplier, updateSupplier, setSupplierStatus,
  listDiscountGroups, type SupplierItem, type DiscountGroupItem
} from '@/api/nasub'

/**
 * 供应商管理面板（/nasub/admin/suppliers，配置与运维目录下）：管理员创建
 * 自己的后台登录账号——固定挂默认「供应商」角色（不挑角色）、可登录、按
 * 角色配置的菜单工作；创建时必选一个折扣分组，绑定落在随账号登记的供应商
 * 档案上，编辑可换组；清单只含自己创建且挂着该角色的账号（父子链接 =
 * create_by），停用即登录链拒登。编辑只管昵称、密码（留空不改）与折扣
 * 分组，用户名是登录身份、角色是页面口径，都不许动。
 */
defineOptions({ name: 'NaSubSupplierPanel' })

const { t } = useI18n()

const table = useTable<SupplierItem, { keyword?: string; status?: string; createdRange?: string[] }>({
  api: q => listSuppliers({
    keyword: q.keyword, status: q.status, createdFrom: q.createdRange?.[0], createdTo: q.createdRange?.[1], pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 状态筛选默认「启用」：进页面先看在用的供应商
  defaultQuery: () => ({ keyword: undefined, status: '2' })
})

// ---- 折扣分组选项：弹窗打开时现拉全量（停用组置灰，保证编辑行绑定的
// 停用组仍能正确回显）----
const groups = ref<DiscountGroupItem[]>([])
const groupsLoading = ref(false)
async function loadGroups() {
  groupsLoading.value = true
  try {
    const res = await listDiscountGroups({ pageIndex: 1, pageSize: 200 })
    groups.value = res.data.list
  } finally {
    groupsLoading.value = false
  }
}

const keys = reactive<{ visible: boolean; row: SupplierItem | null }>({ visible: false, row: null })
function openKeys(row: SupplierItem) {
  keys.row = row
  keys.visible = true
}
const logs = reactive<{ visible: boolean; row: SupplierItem | null }>({ visible: false, row: null })
function openLogs(row: SupplierItem) {
  logs.row = row
  logs.visible = true
}
const saving = ref(false)
// 启停按行显示 busy：共享 saving 会把全部行的开关一起禁用，看不出哪行在忙
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 添加 / 编辑（共用弹窗）----
const formRef = ref<FormInstance>()
const form = reactive<{
  visible: boolean; id: number | null; username: string; nickName: string; password: string; discountGroupId: number | undefined
}>({
  visible: false, id: null, username: '', nickName: '', password: '', discountGroupId: undefined
})
// 密码的必填随模式走：创建必填，编辑留空 = 不修改；长度口径两态一致。
// 折扣分组两态都必选（创建绑定、编辑换绑都不得为空）
const rules: FormRules = {
  username: [
    { required: true, message: () => t('nasub.supplier.rules.usernameRequired'), trigger: 'blur' },
    { max: 32, message: () => t('nasub.supplier.rules.usernameMax'), trigger: 'blur' }
  ],
  nickName: [
    { max: 64, message: () => t('nasub.supplier.rules.nickNameMax'), trigger: 'blur' }
  ],
  password: [
    {
      validator: (_rule, value: string, callback) => {
        if (!form.id && !value) {
          callback(new Error(t('nasub.supplier.rules.passwordRequired')))
          return
        }
        if (value && (value.length < 6 || value.length > 64)) {
          callback(new Error(t('nasub.supplier.rules.passwordRange')))
          return
        }
        callback()
      },
      trigger: 'blur'
    }
  ],
  discountGroupId: [
    { required: true, message: () => t('nasub.supplier.rules.groupRequired'), trigger: 'change' }
  ]
}

async function openAdd() {
  form.id = null
  form.username = ''
  form.nickName = ''
  form.password = ''
  form.discountGroupId = undefined
  form.visible = true
  formRef.value?.clearValidate()
  await loadGroups()
}

async function openEdit(row: SupplierItem) {
  form.id = row.id
  form.username = row.username
  form.nickName = row.nickName || ''
  form.password = ''
  form.discountGroupId = row.discountGroupId || undefined
  form.visible = true
  formRef.value?.clearValidate()
  await loadGroups()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  if (!form.discountGroupId) return
  saving.value = true
  try {
    if (form.id) {
      await updateSupplier(form.id, {
        nickName: form.nickName.trim(),
        password: form.password || undefined,
        discountGroupId: form.discountGroupId
      })
      ElMessage.success(t('nasub.supplier.editOk'))
    } else {
      await addSupplier({
        username: form.username.trim(),
        nickName: form.nickName.trim(),
        password: form.password,
        discountGroupId: form.discountGroupId
      })
      ElMessage.success(t('nasub.supplier.saveOk'))
    }
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
}

// ---- 启停：切换即保存（失败回滚；响应已被拦截器上报，这里只还原状态）----
async function toggleStatus(row: SupplierItem) {
  pendingRows.value.add(row.id)
  try {
    await setSupplierStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.supplier.enableOk' : 'nasub.supplier.disableOk'))
    await table.getList()
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.id)
  }
}

// ---- 结算 / 结算记录（行上两个独立弹窗）：结算勾家族口径的日账单落单；
//      结算记录（原「结算单」改名）列该供应商已落的单 ----
const settle = reactive<{ visible: boolean; row: SupplierItem | null }>({ visible: false, row: null })
function openSettle(row: SupplierItem) {
  settle.row = row
  settle.visible = true
}
const records = reactive<{ visible: boolean; row: SupplierItem | null }>({ visible: false, row: null })
function openRecords(row: SupplierItem) {
  records.row = row
  records.visible = true
}

// 测试钩子：单测在 el-select 被 stub 的 jsdom 里直改表单模型（与
// DiscountGroupDetailDialog 暴露 rows 同一口径）
defineExpose({ form, groups })
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.name-cell { font-weight: 600; }

.group-select { width: 100%; }
</style>
