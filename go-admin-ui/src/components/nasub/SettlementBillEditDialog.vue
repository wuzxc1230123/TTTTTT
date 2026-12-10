<template>
  <!-- 账单行上的「修改」：只改覆盖该账单的结算单的结算金额与备注。汇率不
       在范围（它一改整单子表联动重算，仍走结算单详情里的「修改」）——PUT
       /orders/{id} 要求带汇率，原样回传行上的母表口径值即等于不动。 -->
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="520px"
    top="14vh"
    append-to-body
    class="ga-dlg"
  >
    <el-alert type="info" :closable="false" class="hint">
      {{ $t('nasub.settlements.billEditHint') }}
    </el-alert>
    <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
      <el-form-item :label="$t('nasub.settlements.colExchangeRate')">
        <span>{{ props.bill?.exchangeRate }}</span>
      </el-form-item>
      <el-form-item :label="$t('nasub.settlements.amountLabel')" prop="amount">
        <el-input-number
          v-model="form.amount"
          :min="0"
          :precision="6"
          :controls="false"
          class="amount-input"
        />
      </el-form-item>
      <el-form-item :label="$t('nasub.settlements.remarkLabel')" prop="remark">
        <el-input
          v-model="form.remark"
          type="textarea"
          :rows="2"
          :maxlength="512"
          show-word-limit
          :placeholder="$t('nasub.settlements.remarkPh')"
        />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :disabled="saving" @click="save">
        {{ $t('common.dialogConfirm') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import { updateSettlementOrder, type SettlementRow } from '@/api/nasub'

/**
 * 账单行「修改结算」弹窗（后台结算记录页专用）：从已结账单行进，落到覆
 * 盖它的那张结算单上——金额/备注本来就只存母表，行上显示的是母表口径的
 * 镜像，改的就是那一个值。汇率只读展示。保存成功 emit('updated')，父面
 * 自行刷新。
 */
const props = defineProps<{ bill: SettlementRow | null }>()

const visible = defineModel<boolean>('visible')

const emit = defineEmits<{ updated: [] }>()

const { t } = useI18n()

const dialogTitle = computed(() => {
  const day = props.bill?.billDate || ''
  return day
    ? `${t('nasub.settlements.billEditTitle')} · ${day}`
    : t('nasub.settlements.billEditTitle')
})

const saving = ref(false)
const formRef = ref<FormInstance>()
const form = reactive<{ amount: number; remark: string }>({ amount: 0, remark: '' })
const rules: FormRules = {
  amount: [
    { validator: (_rule, value: number, callback) => {
      if (value === undefined || value === null || value < 0) callback(new Error(t('nasub.settlements.rules.amountNotNegative')))
      else callback()
    }, trigger: 'blur' }
  ]
}

watch(visible, open => {
  if (!open || !props.bill) return
  form.amount = props.bill.settlementAmount
  form.remark = props.bill.remark || ''
  formRef.value?.clearValidate()
})

async function save() {
  if (!props.bill?.settlementId) return
  // 先进 loading 再校验（与结算/结算单修改弹窗同款）：不让异步校验的窗口漏进第二笔提交
  saving.value = true
  try {
    const valid = await formRef.value?.validate().catch(() => false)
    if (!valid) return
    await updateSettlementOrder(props.bill.settlementId, {
      exchangeRate: props.bill.exchangeRate,
      amount: form.amount,
      remark: form.remark.trim() || undefined
    })
    visible.value = false
    ElMessage.success(t('nasub.settlements.orderEditOk'))
    emit('updated')
  } finally {
    saving.value = false
  }
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.amount-input { width: 200px; }
</style>
