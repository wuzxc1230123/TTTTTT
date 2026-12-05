<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="userId" :actions-width="130">
          <template #search>
            <el-form-item :label="$t('nasub.users.username')">
              <el-input v-model="table.query.username" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.users.nickName')">
              <el-input v-model="table.query.nickName" clearable />
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button
              v-permisaction="['nasub:subs:manage']"
              type="primary"
              @click="openCreate"
            >{{ $t('nasub.subs.createTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.users.username')" prop="username" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.nickName')" prop="nickName" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.madeAt')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.channels')" prop="channels" min-width="90" />

          <template #actions="{ row }">
            <!-- 渠道管理：复用渠道管理页的主表面板弹窗（SupplierSuppliesDialog，
                 后端按 user_id 收窄，总代只能看到自己家族内的——范围由 Caller
                 划定），与供应商管理页同名按钮同一条路径 -->
            <el-button link type="primary" @click="openChannels(row)">
              {{ $t('nasub.subs.viewChannels') }}
            </el-button>
            <!-- 修改：改名/重置密码（仅名下子供应商；类型不可改） -->
            <el-button
              v-permisaction="['nasub:subs:manage']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.subs.familyHint') }}</el-alert>

    <!-- 创建子供应商：建号（工作台角色，归属本总代）+ level=3 档案一步完成 -->
    <el-dialog v-model="make.visible" :title="$t('nasub.subs.createTitle')" width="440px" :close-on-click-modal="false">
      <el-form :model="make.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.username')" required>
          <el-input v-model="make.model.username" maxlength="64" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.password')" required>
          <el-input v-model="make.model.password" type="password" show-password maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="make.model.nickName" maxlength="128" />
        </el-form-item>
        <div class="form-hint">{{ $t('nasub.subs.createHint') }}</div>
      </el-form>
      <template #footer>
        <el-button @click="make.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="make.loading" :disabled="!makeReady" @click="makeRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 修改子供应商：改名 + 可选重置密码；归属与类型（level 3）不可在此改 -->
    <el-dialog v-model="edit.visible" :title="$t('common.edit')" width="440px" :close-on-click-modal="false">
      <el-form :model="edit.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.username')">
          <el-input :model-value="edit.model.username" disabled />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="edit.model.nickName" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.newPwd')">
          <el-input v-model="edit.model.password" type="password" show-password maxlength="128" :placeholder="$t('nasub.users.newPwdHint')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="edit.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="edit.loading" :disabled="!editReady" @click="editRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 名下批次弹窗（渠道管理）：与渠道管理页（/nasub/admin/channels）同一
         个主表面板（SuppliesPanel，经 SupplierSuppliesDialog 挂载），同款
         搜索（批次名称/类型/状态）与列（名称/类型/已用/已结/待结/状态/
         创建时间/归属人）；数据按该子供应商 user_id 收窄（后端按家族展开），
         readonly 纯读——无测试/启停，状态退为标签 -->
    <SupplierSuppliesDialog v-model:visible="chans.visible" :supplier="chans.supplier" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import SupplierSuppliesDialog from '@/components/nasub/SupplierSuppliesDialog.vue'
import { useTable } from '@/composables'
import { listSubSuppliers, createSubSupplier, updateSubSupplier, type SupplierView } from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubPortalSubs' })

const { t } = useI18n()

// ── The list（服务端分页；账号/昵称模糊匹配） ──────────────────────
const table = useTable<SupplierView, { username?: string; nickName?: string }>({
  api: q => listSubSuppliers({
    username: q.username || undefined,
    nick_name: q.nickName || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'userId',
  defaultQuery: () => ({ username: undefined, nickName: undefined })
})

// ── 创建子供应商（建号+档案一步，与管理员建供应商同） ───────────────
const make = reactive({
  visible: false, loading: false,
  model: { username: '', password: '', nickName: '' }
})
const makeReady = computed(() =>
  make.model.username.trim().length >= 3 &&
  make.model.password.length >= 6 &&
  make.model.nickName.trim() !== '')

const openCreate = () => {
  make.model = { username: '', password: '', nickName: '' }
  make.visible = true
}

const makeRun = async() => {
  make.loading = true
  try {
    await createSubSupplier({
      username: make.model.username.trim(),
      password: make.model.password,
      nickName: make.model.nickName.trim()
    })
    ElMessage.success(t('common.addSuccess'))
    make.visible = false
    await table.getList()
  } finally {
    make.loading = false
  }
}

// ── 修改子供应商（改名/重置密码；密码空 = 不改） ────────────────────
const edit = reactive({
  visible: false, loading: false,
  model: { id: 0, username: '', nickName: '', password: '' }
})
const editReady = computed(() =>
  edit.model.nickName.trim() !== '' &&
  (edit.model.password === '' || edit.model.password.length >= 6))

const openEdit = (row: SupplierView) => {
  edit.model = { id: row.userId, username: row.username, nickName: row.nickName, password: '' }
  edit.visible = true
}

const editRun = async() => {
  edit.loading = true
  try {
    await updateSubSupplier(edit.model.id, {
      nickName: edit.model.nickName.trim(),
      password: edit.model.password || undefined
    })
    ElMessage.success(t('common.editSuccess'))
    edit.visible = false
    await table.getList()
  } finally {
    edit.loading = false
  }
}

// ── 名下批次弹窗（渠道管理）：复用渠道管理页主表面板（SupplierSuppliesDialog
//    → SuppliesPanel），按该子供应商 user_id 收窄（后端把供应商的过滤限制
//    在家族内）；destroy-on-close 每次打开按当前供应商重挂载重查 ──
const chans = reactive<{ visible: boolean; supplier: SupplierView | null }>({ visible: false, supplier: null })

const openChannels = (row: SupplierView) => {
  chans.supplier = row
  chans.visible = true
}

/** Timestamp to the minute -- the list's 成为子供应商 column. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.5; }
</style>
