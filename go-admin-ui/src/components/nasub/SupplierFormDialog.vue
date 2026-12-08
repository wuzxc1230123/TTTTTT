<template>
  <!-- 新建与修改共用一个弹窗壳：同一组字段（类型 / 账号 / 密码 / 昵称），次序、
       必填与提示各按口径——supplier 为空是新建，给了行是修改。
       新建：建号 + 工作台角色 + 档案一步，无需绕 sys-user——类型选总代时赋
       nasub_portal_master 角色，可发展子供应商；子供应商由总代自建。
       修改：昵称、可选的密码重置与类型（1↔2 互换工作台角色：供应商 ↔ 总代）；
       子供应商的类型不可改（归属其总代），昵称与密码仍可在此纠正。 -->
  <el-dialog
    v-model="visible"
    :title="supplier ? $t('common.edit') : $t('nasub.users.createTitle')"
    width="440px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <el-form :model="model" label-width="auto" @submit.prevent>
      <template v-if="supplier">
        <el-form-item :label="$t('nasub.users.username')">
          <el-input :model-value="model.username" disabled />
        </el-form-item>
        <el-form-item v-if="model.level !== 3" :label="$t('nasub.users.level')">
          <el-radio-group v-model="model.level">
            <el-radio :value="1">{{ $t('nasub.users.level1') }}</el-radio>
            <el-radio :value="2">{{ $t('nasub.users.level2') }}</el-radio>
          </el-radio-group>
          <div class="form-hint">{{ $t('nasub.users.levelChangeHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="model.nickName" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.newPwd')">
          <el-input v-model="model.password" type="password" show-password maxlength="128" :placeholder="$t('nasub.users.newPwdHint')" />
        </el-form-item>
      </template>
      <template v-else>
        <el-form-item :label="$t('nasub.users.level')" required>
          <el-radio-group v-model="model.level">
            <el-radio :value="1">{{ $t('nasub.users.level1') }}</el-radio>
            <el-radio :value="2">{{ $t('nasub.users.level2') }}</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.username')" required>
          <el-input v-model="model.username" maxlength="64" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.password')" required>
          <el-input v-model="model.password" type="password" show-password maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="model.nickName" maxlength="128" />
        </el-form-item>
        <div class="form-hint">{{ model.level === 2 ? $t('nasub.users.createMasterHint') : $t('nasub.users.createHint') }}</div>
      </template>
    </el-form>
    <template #footer>
      <el-button @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :loading="loading" :disabled="!ready" @click="run">{{ $t('common.dialogConfirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import { createSupplier, updateSupplier, type SupplierView } from '@/api/nasub'

/**
 * 供应商的新建 / 修改弹窗（供应商管理页）。两种口径的差别只在表单体与提交
 * 的那一个接口：状态、就绪判定与提交后的收尾（关窗、通知页面刷新）共用。
 * 子供应商（level 3）的提交类型固定 0 = 不变。
 */
const props = defineProps<{ supplier: SupplierView | null }>()
const emit = defineEmits<{ saved: [] }>()

const { t } = useI18n()

const visible = defineModel<boolean>('visible')

// ── 表单：修改时类型带上当前层级（level 3 行的类型项隐藏、提交固定 0） ──
const blank = () => ({ id: 0, username: '', nickName: '', password: '', level: 1 })
const model = ref(blank())

const fill = () => {
  const row = props.supplier
  if (!row) {
    model.value = blank()
    return
  }
  model.value = {
    id: row.userId,
    username: row.username,
    nickName: row.nickName,
    password: '',
    level: row.level === 2 ? 2 : row.level === 3 ? 3 : 1
  }
}

// 打开（页面置 visible = true）即按目标行回填。immediate 让「挂载时已打开」
// 也走同一条路。
watch(visible, v => {
  if (v) fill()
}, { immediate: true })

// 新建：账号 ≥ 3 字、密码 ≥ 6 位、昵称非空；修改：昵称非空，密码留空 = 不改
const ready = computed(() => {
  const m = model.value
  if (!props.supplier) {
    return m.username.trim().length >= 3 && m.password.length >= 6 && m.nickName.trim() !== ''
  }
  return m.nickName.trim() !== '' && (m.password === '' || m.password.length >= 6)
})

const loading = ref(false)

const run = async() => {
  loading.value = true
  try {
    const m = model.value
    if (props.supplier) {
      await updateSupplier(m.id, {
        nickName: m.nickName.trim(),
        password: m.password || undefined,
        level: m.level === 3 ? 0 : m.level
      })
      ElMessage.success(t('common.editSuccess'))
    } else {
      await createSupplier({
        username: m.username.trim(),
        password: m.password,
        nickName: m.nickName.trim(),
        level: m.level
      })
      ElMessage.success(t('common.addSuccess'))
    }
    visible.value = false
    emit('saved')
  } finally {
    loading.value = false
  }
}
</script>
