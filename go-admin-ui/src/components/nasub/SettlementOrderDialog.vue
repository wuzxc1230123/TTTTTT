<template>
  <!-- 结算单详情（母表 + 关联账单 + 逐模型子表）：结算回承/行上「结算单」/
       「上次结算」的查看口。editable（后台）带「修改」——母表的汇率/结算金
       额/备注可改，改汇率时子表金额联动重算、合计预填可覆盖。 -->
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="820px"
    top="6vh"
    append-to-body
    class="ga-dlg"
  >
    <div v-loading="loading">
      <!-- 母表摘要 -->
      <el-descriptions v-if="order" :column="3" size="small" border class="master">
        <el-descriptions-item :label="$t('nasub.settlements.orderThrough')">
          {{ order.settledThrough }}
          <span class="muted">（{{ $t('nasub.settlements.orderBillCount', { n: order.billCount }) }}）</span>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.settlements.colUsage')">
          ${{ money(order.settledUsage) }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.settlements.rateLabel')">
          {{ order.exchangeRate }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.settlements.amountLabel')">
          <span class="amount">¥{{ formatCny(order.amount) }}</span>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.settlements.orderCreator')" :span="2">
          {{ order.createdByName }} · <DateCell :value="order.createdAt * 1000" />
        </el-descriptions-item>
        <el-descriptions-item v-if="order.remark" :label="$t('nasub.settlements.remarkLabel')" :span="3">
          {{ order.remark }}
        </el-descriptions-item>
      </el-descriptions>

      <!-- 修改表单（editable）：汇率/结算金额/备注，改汇率时子表金额联动
           重算、合计预填可覆盖 -->
      <el-form v-if="editing" ref="formRef" :model="form" :rules="rules" label-width="auto" class="edit-form">
        <el-form-item :label="$t('nasub.settlements.rateLabel')" prop="exchangeRate">
          <el-input-number
            v-model="form.exchangeRate"
            :min="0.0001"
            :precision="4"
            :step="0.1"
            :controls="false"
            class="rate-input"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.settlements.amountLabel')" prop="amount">
          <el-input-number
            v-model="form.amount"
            :min="0"
            :precision="6"
            :controls="false"
            class="rate-input"
          />
          <span class="form-hint">{{ $t('nasub.settlements.computedHint', { v: formatCny(computedTotal) }) }}</span>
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

      <!-- 修改时子表金额按新汇率联动重算（用量与折扣是账单事实，不动） -->
      <template v-if="rows.length">
        <div class="section-title">{{ $t('nasub.settlements.orderItems') }}</div>
        <el-table :data="rows" row-key="modelName" size="small">
          <el-table-column :label="$t('nasub.settlements.colModel')" prop="modelName" min-width="200" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
            <template #default="{ row }">${{ money(row.usageUsd) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.colRate')" min-width="90" align="right">
            <template #default="{ row }">
              <span :class="{ 'muted': row.rate === 1 }">{{ rateFmt(row.rate) }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.rateLabel')" min-width="90" align="right">
            <template #default>{{ fxNow }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.settlements.amountLabel')" min-width="120" align="right">
            <template #default="{ row }">¥{{ formatCny(row.amount) }}</template>
          </el-table-column>
        </el-table>
      </template>

      <!-- 关联账单：这次结的是哪几天的账、各耗多少 -->
      <template v-if="order && order.bills && order.bills.length">
        <div class="section-title">{{ $t('nasub.settlements.orderBills') }}</div>
        <el-table :data="order.bills" row-key="id" size="small">
          <el-table-column :label="$t('nasub.settlements.colBillDate')" prop="billDate" min-width="110" />
          <el-table-column :label="$t('nasub.settlements.colUsage')" min-width="120" align="right">
            <template #default="{ row }">${{ money(row.usageUsd) }}</template>
          </el-table-column>
        </el-table>
      </template>
    </div>

    <template #footer>
      <el-button @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
      <el-button v-if="editable && !editing" type="primary" @click="startEdit">
        {{ $t('nasub.settlements.orderEdit') }}
      </el-button>
      <template v-if="editing">
        <el-button @click="editing = false">{{ $t('nasub.settlements.orderEditCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="save">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import DateCell from '@/components/DateCell/index.vue'
import { money, formatCny } from '@/utils/format'
import {
  getSettlementOrder, updateSettlementOrder,
  type SettlementOrderView, type SettlementOrderItem
} from '@/api/nasub'

/**
 * 结算单详情弹窗（共享组件）：母表（结算到哪天/覆盖账单数/用量合计/汇率/
 * 结算金额/备注/经手人）+ 关联账单（哪几天的账）+ 逐模型子表（用量/折扣/
 * 汇率/结算金额，金额降序）。打开即拉。editable（后台面）带「修改」：
 * 只改母表的汇率/结算金额/备注——改汇率时子表金额按新汇率联动重算（预览
 * 即所见），合计预填计算值、可手改覆盖；用量/折扣/关联账单是账单事实，
 * 不在修改范围。保存成功后 emit('updated')，父面自行刷新。
 */
const props = defineProps<{
  orderId: number | null
  /** 后台面可修改（工作台只读） */
  editable?: boolean
}>()

const visible = defineModel<boolean>('visible')

const emit = defineEmits<{ updated: [] }>()

const { t } = useI18n()

const dialogTitle = computed(() => {
  const who = order.value?.username || ''
  return who
    ? `${t('nasub.settlements.orderTitle')} · ${who}`
    : t('nasub.settlements.orderTitle')
})

const order = ref<SettlementOrderView | null>(null)
const loading = ref(false)

watch(visible, async open => {
  if (!open || !props.orderId) return
  editing.value = false
  loading.value = true
  order.value = null
  try {
    const res = await getSettlementOrder(props.orderId)
    order.value = res.data ?? null
  } catch {
    // 拦截器已上报；空面照旧展示，用户可关窗重开重试
  } finally {
    loading.value = false
  }
})

// ---- 修改（editable）：汇率/结算金额/备注 ----
const editing = ref(false)
const saving = ref(false)
const formRef = ref<FormInstance>()
const form = reactive<{ exchangeRate: number; amount: number; remark: string }>({
  exchangeRate: 0, amount: 0, remark: ''
})
const rules: FormRules = {
  exchangeRate: [
    { required: true, message: () => t('nasub.settlements.rules.rateRequired'), trigger: 'blur' },
    { validator: (_rule, value: number, callback) => {
      if (!value || value <= 0) callback(new Error(t('nasub.settlements.rules.ratePositive')))
      else callback()
    }, trigger: 'blur' }
  ],
  amount: [
    { validator: (_rule, value: number, callback) => {
      if (value === undefined || value === null || value < 0) callback(new Error(t('nasub.settlements.rules.amountNotNegative')))
      else callback()
    }, trigger: 'blur' }
  ]
}

function startEdit() {
  if (!order.value) return
  form.exchangeRate = order.value.exchangeRate
  form.amount = order.value.amount
  form.remark = order.value.remark || ''
  editing.value = true
  formRef.value?.clearValidate()
}

async function save() {
  if (!order.value) return
  // 先进 loading 再校验（与结算弹窗同款）：不让异步校验的窗口漏进第二笔提交
  saving.value = true
  try {
    const valid = await formRef.value?.validate().catch(() => false)
    if (!valid) return
    const res = await updateSettlementOrder(order.value.id, {
      exchangeRate: form.exchangeRate,
      amount: form.amount,
      remark: form.remark.trim() || undefined
    })
    order.value = res.data ?? order.value
    editing.value = false
    ElMessage.success(t('nasub.settlements.orderEditOk'))
    emit('updated')
  } finally {
    saving.value = false
  }
}

// ---- 子表：只读=后端回读值；修改=按表单汇率现算的预览（后端重算口径
//      同款：汇率 × 用量 × 折扣）----
const rows = computed<SettlementOrderItem[]>(() => {
  if (editing.value) {
    return (order.value?.items ?? []).map(it => ({
      ...it,
      amount: form.exchangeRate * it.usageUsd * it.rate
    }))
  }
  return order.value?.items ?? []
})

// 汇率列展示：修改时跟着表单走，只读时用母表值
const fxNow = computed(() => (editing.value ? form.exchangeRate : order.value?.exchangeRate ?? 0))

// 计算合计（Σ 子表金额）——「手改金额 vs 计算值」的对照口径
const computedTotal = computed(() => rows.value.reduce((sum, it) => sum + it.amount, 0))

// 折扣展示：0.1 = 一折的口径直接给小数（与折扣分组页一致）；面值弱化显示
const rateFmt = (rate: number) => (rate > 0 ? rate.toFixed(4).replace(/0+$/, '').replace(/\.$/, '') : '0')
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.amount {
  font-weight: 600;
  color: var(--el-color-primary);
}

.master { margin-bottom: 16px; }

.section-title {
  font-weight: 600;
  font-size: 13px;
  margin: 16px 0 8px;
}

.edit-form { margin-top: 16px; }

.rate-input { width: 200px; }

.form-hint {
  margin-left: 12px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
