<template>
  <!-- 第二步：结算确认 — 勾选账单的面额/应付合计 + 汇率 → 支付金额（自动 =
       应付合计 ÷ 汇率，两位小数，允许修改）。消耗与面额随账单由服务端冻结，
       这里只展示勾选的合计 -->
  <el-dialog v-model="visible" :title="$t('nasub.users.settleSelected')" width="560px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
    <el-descriptions :column="2" border size="small" class="recon-card">
      <el-descriptions-item :label="$t('nasub.users.settleBills')">
        {{ billCount }}
      </el-descriptions-item>
      <el-descriptions-item :label="$t('nasub.users.face')">
        {{ checkedFace.toFixed(5) }}
      </el-descriptions-item>
      <!-- 结算金额 = 勾选应付合计（自动支付金额由它 ÷ 汇率算得）：与账单表的
           「结算金额」列同一口径、同一键——曾错标成「面额」，两步之间同一
           数字换名字，财务核对时无从对起 -->
      <el-descriptions-item :label="$t('nasub.users.remaining')" :span="2">
        {{ autoAmount.toFixed(5) }}
      </el-descriptions-item>
    </el-descriptions>
    <div class="form-hint">{{ $t('nasub.users.amountHint') }}</div>
    <!-- 子行发起的登记：流水落在其总代名下，确认时说明去向 -->
    <div v-if="level === 3" class="form-hint">{{ $t('nasub.users.settledByMasterHint') }}</div>
    <el-form :model="model" label-width="auto">
      <el-form-item :label="$t('nasub.users.exchangeRate')" required>
        <el-input-number
          v-model="model.exchangeRate"
          :min="0.0001"
          :max="10000"
          :precision="4"
          :step="0.1"
          class="rate-input"
        />
        <div class="form-hint">{{ $t('nasub.users.exchangeRateHint') }}</div>
      </el-form-item>
      <el-form-item :label="$t('nasub.users.payAmount')" required>
        <el-input-number v-model="model.amountUsd" :min="0" :max="1e12" :precision="2" :step="100" />
        <el-button link type="primary" @click="applyAutoPayment">
          {{ $t('nasub.users.resetAuto') }}
        </el-button>
        <div class="form-hint">{{ $t('nasub.users.amountHint') }}</div>
      </el-form-item>
      <el-form-item :label="$t('nasub.users.paidAt')">
        <el-date-picker
          v-model="model.paidAt"
          type="datetime"
          value-format="X"
          :clearable="true"
          :placeholder="$t('nasub.users.paidAtHint')"
        />
      </el-form-item>
      <el-form-item :label="$t('nasub.users.note')">
        <el-input v-model="model.note" type="textarea" maxlength="200" show-word-limit />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="visible = false">{{ $t('common.dialogBack') }}</el-button>
      <el-button type="primary" :loading="loading" @click="run">{{ $t('common.dialogConfirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import { recordSettlement, type SettleBillRow } from '@/api/nasub'

/**
 * 「登记结账」第二步：结算确认。拿到第一步勾选的账单，展示面额 / 应付合计，
 * 由汇率算出支付金额（应付合计 ÷ 汇率，两位小数，允许手改）并登记——提交
 * 只带账单 id 与金额，消耗与面额由服务端从账单冻结值算出。登记成功对外发
 * done，第一步据此关窗并通知页面刷新列表。
 *
 * 备注与期间时间只在「新一轮登记」时清零（调用方换 key 重挂本组件），
 * 返回第一步改了勾选再进来，已填的备注还在。
 */
const props = defineProps<{
  /** 结算落在哪个供应商名下。 */
  userId: number
  /** 供应商类型：3 = 子供应商，确认页多一句去向说明。 */
  level: number
  /** 第一步勾选的批次账单。 */
  bills: SettleBillRow[]
}>()
const emit = defineEmits<{ done: [] }>()

const { t } = useI18n()

const visible = defineModel<boolean>('visible')

const billCount = ref(0)
const autoAmount = ref(0)
// 面额合计（美元，面额口径）：确认页展示用（随流水冻结的值由服务端从账单算出）
const checkedFace = computed(() =>
  props.bills.reduce((s, r) => s + Number(r.faceUsd || 0), 0))

const model = reactive({
  amountUsd: 0, note: '', paidAt: undefined as string | undefined,
  // 美元兑人民币汇率（默认 6.7）：支付金额 = 应付合计 ÷ 汇率
  exchangeRate: 6.7
})

// 自动支付金额：应付合计 ÷ 汇率（保留两位小数）
const autoPayment = computed(() => {
  const rate = Number(model.exchangeRate) || 6.7
  return autoAmount.value / rate
})
const applyAutoPayment = () => {
  model.amountUsd = Number(autoPayment.value.toFixed(2))
}
// 汇率是自动金额的一部分：改汇率即按当前汇率重算（仍可手动再改）
watch(() => model.exchangeRate, applyAutoPayment)

// 上次登记用的汇率（localStorage）：6.7 的默认值曾与真实汇率脱节且无人记得
// 改过——同一管理员第二次登记时带出上次的值。
const EXCHANGE_RATE_KEY = 'nasub.exchangeRate'
const lastExchangeRate = (): number => {
  const saved = Number(localStorage.getItem(EXCHANGE_RATE_KEY))
  return saved > 0 ? saved : 6.7
}

// 打开（第一步置 visible = true）：按勾选重算账单数与应付合计，带出上次的
// 汇率，支付金额回到自动值
watch(visible, v => {
  if (!v) return
  billCount.value = props.bills.length
  // 应付合计 = 所选账单的面额×折扣之和（结算金额合计，5 位精度）
  autoAmount.value = Number(props.bills.reduce((s, r) => s + Number(r.payableUsd || 0), 0).toFixed(5))
  model.exchangeRate = lastExchangeRate()
  applyAutoPayment()
}, { immediate: true })

const loading = ref(false)

const run = async() => {
  loading.value = true
  try {
    const rate = Number(model.exchangeRate) || 6.7
    localStorage.setItem(EXCHANGE_RATE_KEY, String(rate))
    // 消耗与面额不传：服务端从勾选账单的冻结值算出并随流水冻结
    await recordSettlement(props.userId, {
      amountUsd: model.amountUsd,
      exchangeRate: rate,
      note: model.note,
      paidAt: model.paidAt ? Number(model.paidAt) : undefined,
      billIds: props.bills.map(r => r.billId)
    })
    ElMessage.success(t('common.addSuccess'))
    visible.value = false
    emit('done')
  } finally {
    loading.value = false
  }
}
</script>

<style lang="scss" scoped>
.recon-card { margin-bottom: 16px; }

// 汇率框不占整行（el-form-item 内默认会被 input-number 撑开）
.rate-input { width: 180px; }
</style>
