<template>
  <!-- 修改密码弹窗（导航栏头像下拉发起）：亮出当前登录账号，再收旧密码、
       新密码与确认密码。校验口径与个人中心的修改密码页签一致；成功即收起。 -->
  <el-dialog
    v-model="visible"
    :title="$t('layout.resetPwd')"
    width="440px"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
    @closed="resetForm"
  >
    <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
      <el-form-item :label="$t('profile.username')">
        <span class="reset-pwd-account">{{ account }}</span>
      </el-form-item>
      <el-form-item :label="$t('profile.password.old')" prop="oldPassword">
        <el-input
          v-model="form.oldPassword"
          type="password"
          autocomplete="off"
          :placeholder="$t('profile.password.oldPlaceholder')"
        />
      </el-form-item>
      <el-form-item :label="$t('profile.password.new')" prop="newPassword">
        <el-input
          v-model="form.newPassword"
          type="password"
          autocomplete="off"
          :placeholder="$t('profile.password.newPlaceholder')"
        />
      </el-form-item>
      <el-form-item :label="$t('profile.password.confirm')" prop="confirmPassword">
        <el-input
          v-model="form.confirmPassword"
          type="password"
          autocomplete="off"
          :placeholder="$t('profile.password.confirmPlaceholder')"
        />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :loading="saving" @click="submit">{{ $t('common.dialogConfirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { updateUserPwd } from '@/api/admin/sys-user'
import { useUserStore } from '@/stores/user'

/**
 * 修改密码弹窗。账号一行来自会话（getinfo 的 userName，缺了回落到昵称），
 * 让改密码的人看得见自己在改谁；三条口令的必填/长度/一致性与个人中心页签
 * 同一套规则（views/profile/resetPwd.vue）。request.ts 对非 200 信封已自行
 * 弹错，这里只在成功时说话。
 */
const visible = defineModel<boolean>('visible', { default: false })

const { t } = useI18n()
const userStore = useUserStore()

const account = computed(() => userStore.userName || userStore.name || '—')

const formRef = ref<FormInstance>()
const saving = ref(false)
const form = reactive({
  oldPassword: '',
  newPassword: '',
  confirmPassword: ''
})

// 每次渲染重建：文案取自当次语言的 t()，切语言后已显示的错误会随 el-form
// 的规则复核重画（与 views/profile/resetPwd.vue 同款做法）。
const rules = computed<FormRules>(() => {
  const equalToPassword = (_rule: unknown, value: string, callback: (error?: Error) => void) => {
    if (form.newPassword !== value) {
      callback(new Error(t('profile.password.rules.mismatch')))
    } else {
      callback()
    }
  }
  return {
    oldPassword: [
      { required: true, message: t('profile.password.rules.oldRequired'), trigger: 'blur' }
    ],
    newPassword: [
      { required: true, message: t('profile.password.rules.newRequired'), trigger: 'blur' },
      { min: 6, max: 20, message: t('profile.password.rules.length'), trigger: 'blur' }
    ],
    confirmPassword: [
      { required: true, message: t('profile.password.rules.confirmRequired'), trigger: 'blur' },
      { required: true, validator: equalToPassword, trigger: 'blur' }
    ]
  }
})

const resetForm = () => {
  form.oldPassword = ''
  form.newPassword = ''
  form.confirmPassword = ''
  formRef.value?.clearValidate()
}

const submit = async() => {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return

  saving.value = true
  try {
    const response = await updateUserPwd(form.oldPassword, form.newPassword)
    if (response.code === 200) {
      ElMessage.success(response.msg || t('layout.resetPwdSuccess'))
      visible.value = false
    }
  } catch {
    // 非 200 信封由 request.ts 弹错并 reject，弹窗留着好重试
  } finally {
    saving.value = false
  }
}
</script>

<style lang="scss" scoped>
.reset-pwd-account {
  color: var(--el-text-color-regular);
  font-weight: 600;
  line-height: 32px;
}
</style>
