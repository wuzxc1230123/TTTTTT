<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="userId" :actions-width="170">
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
              v-permisaction="['nasub:users:supplier']"
              type="primary"
              @click="openCreate"
            >{{ $t('nasub.users.createTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.users.username')" prop="username" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.nickName')" prop="nickName" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.madeAt')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.channels')" prop="channels" min-width="90" />
          <!-- 已用/待结与对账同口径（含软删渠道）：在列表上就能排序盯住欠款 -->
          <el-table-column :label="$t('nasub.users.used')" min-width="110">
            <template #default="{ row }">{{ Number(row.used ?? 0).toFixed(4) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.settlement')" min-width="110">
            <template #default="{ row }">{{ Number(row.settlement ?? 0).toFixed(4) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.pending')" min-width="110">
            <template #default="{ row }">
              <el-tooltip v-if="row.pending < 0" :content="$t('nasub.users.paidAhead')" placement="top">
                <span class="pend-negative">{{ row.pending.toFixed(4) }}</span>
              </el-tooltip>
              <span v-else :class="{ 'pend-due': row.pending > 0 }">{{ row.pending.toFixed(4) }}</span>
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button
              v-permisaction="['nasub:users:settle']"
              link
              type="primary"
              @click="openSettle(row)"
            >{{ $t('nasub.users.settle') }}</el-button>
            <el-button
              v-permisaction="['nasub:users:settle']"
              link
              type="primary"
              @click="openPayments(row)"
            >{{ $t('nasub.users.payments') }}</el-button>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.users.makeHint') }}</el-alert>

    <!-- Create a supplier: the account, the workspace role and the profile in
         one step -- no detour through sys-user first. -->
    <el-dialog v-model="make.visible" :title="$t('nasub.users.createTitle')" width="440px" :close-on-click-modal="false">
      <el-form :model="make.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.username')" required>
          <el-input v-model="make.model.username" maxlength="64" />
        </el-form-item>
        <el-form-item :label="$t('nasub.proof.password')" required>
          <el-input v-model="make.model.password" type="password" show-password maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="make.model.nickName" maxlength="128" />
        </el-form-item>
        <div class="form-hint">{{ $t('nasub.users.createHint') }}</div>
      </el-form>
      <template #footer>
        <el-button @click="make.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="make.loading" :disabled="!makeReady" @click="makeRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 第一步：登记结账 — 该供应商所有渠道的表格（当前消耗/上次结款/折扣/
         剩余结款），多选要结的渠道 -->
    <el-dialog v-model="settle.visible" :title="$t('nasub.users.settle')" width="720px" :close-on-click-modal="false">
      <div class="items-box">
        <!-- 过滤条：名称/号池/模板，改变即回第一页重查 -->
        <div class="items-toolbar">
          <el-input
            v-model="itemQuery.name"
            clearable
            :placeholder="$t('nasub.users.name')"
            class="filter-name"
            @change="searchItems"
          />
          <el-select v-model="itemQuery.poolId" clearable filterable :placeholder="$t('nasub.channels.pool')" class="filter-select" @change="searchItems">
            <el-option v-for="p in poolFilter" :key="p.id" :value="p.id" :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`" />
          </el-select>
          <el-select v-model="itemQuery.templateId" clearable filterable :placeholder="$t('nasub.channels.template')" class="filter-select" @change="searchItems">
            <el-option v-for="tp in templateFilter" :key="tp.id" :value="tp.id" :label="tp.name" />
          </el-select>
        </div>
        <div class="items-toolbar">
          <span class="form-hint">
            {{ $t('nasub.users.checkedOf', { checked: checkedRows.length, total: settleItems?.count ?? 0 }) }}
            · {{ $t('nasub.users.remaining') }} {{ checkedRemaining.toFixed(4) }}
          </span>
        </div>
        <el-table
          ref="itemsTable"
          :data="itemRows"
          row-key="channelId"
          size="small"
          max-height="300"
          @selection-change="onItemsSel"
        >
          <!-- reserve-selection：跨页保留勾选 -->
          <el-table-column type="selection" width="42" reserve-selection />
          <el-table-column label="#" prop="channelId" width="70" />
          <el-table-column prop="name" min-width="150" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.lastSettle')" width="140">
            <template #default="{ row }">{{ row.watermark ? fmtMinute(row.watermark * 1000) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.currentUsage')" width="105">
            <template #default="{ row }">{{ row.faceAllUsd.toFixed(4) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
            <template #default="{ row }">{{ row.rate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.remaining')" width="105">
            <template #default="{ row }">{{ row.payableUsd.toFixed(4) }}</template>
          </el-table-column>
        </el-table>
        <Pagination
          v-show="(settleItems?.count ?? 0) > itemQuery.pageSize"
          :total="settleItems?.count ?? 0"
          :page="itemQuery.page"
          :limit="itemQuery.pageSize"
          @pagination="onItemsPage"
        />
        <div v-if="settleItems?.degraded?.length" class="form-hint items-degraded">
          {{ $t('nasub.users.degradedHint') }}{{ settleItems.degraded.join(', ') }}
        </div>
      </div>
      <template #footer>
        <span class="form-hint settle-footer-hint">
          {{ $t('nasub.users.checkedOf', { checked: checkedRows.length, total: settleItems?.count ?? 0 }) }}
          · {{ $t('nasub.users.remaining') }} {{ checkedRemaining.toFixed(4) }}
        </span>
        <el-button @click="settle.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button
          type="primary"
          :disabled="checkedRows.length === 0"
          @click="openSettleConfirm"
        >{{ $t('nasub.users.settleSelected') }}</el-button>
      </template>
    </el-dialog>

    <!-- 第二步：结算确认 — 支付金额（自动计算，允许修改）+ 备注，proof 后提交 -->
    <el-dialog v-model="settleConfirm.visible" :title="$t('nasub.users.settleSelected')" width="480px" :close-on-click-modal="false">
      <el-descriptions :column="2" border size="small" class="recon-card">
        <el-descriptions-item :label="$t('nasub.users.settleChannels')">
          {{ settleConfirm.channelCount }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.users.selectedPayable')">
          {{ settleConfirm.autoAmount.toFixed(4) }}
        </el-descriptions-item>
      </el-descriptions>
      <el-form :model="settle.model" label-width="auto">
        <el-form-item :label="$t('nasub.users.payAmount')" required>
          <el-input-number v-model="settle.model.amountUsd" :min="0" :max="1e12" :precision="6" :step="100" />
          <el-button link type="primary" @click="settle.model.amountUsd = Number(settleConfirm.autoAmount.toFixed(6))">
            {{ $t('nasub.users.resetAuto') }}
          </el-button>
          <div class="form-hint">{{ $t('nasub.users.amountHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.paidAt')">
          <el-date-picker
            v-model="settle.model.paidAt"
            type="datetime"
            value-format="X"
            :clearable="true"
            :placeholder="$t('nasub.users.paidAtHint')"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.note')">
          <el-input v-model="settle.model.note" type="textarea" maxlength="200" show-word-limit />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="settleConfirm.visible = false">{{ $t('common.dialogBack') }}</el-button>
        <el-button type="primary" :loading="settle.loading" @click="settleRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- proof 弹窗：登记结账动的是钱，与上号同一道密码二次验证 -->
    <el-dialog v-model="proof.visible" :title="$t('nasub.proof.dialogTitle')" width="400px" :close-on-click-modal="false">
      <el-form @submit.prevent>
        <el-form-item :label="$t('nasub.proof.password')">
          <el-input v-model="proof.password" type="password" show-password @keyup.enter="proofRun" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="proof.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="proof.loading" @click="proofRun">{{ $t('nasub.proof.confirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- All recorded payments of one supplier, newest first, with a date
         filter and paging; the total follows the filter. -->
    <el-dialog v-model="payments.visible" :title="paymentsTitle" width="760px">
      <div class="payments-toolbar">
        <el-date-picker
          v-model="payments.range"
          type="datetimerange"
          value-format="X"
          :clearable="false"
        />
        <el-button type="primary" :loading="payments.loading" @click="searchPayments">
          {{ $t('common.search') }}
        </el-button>
        <!-- 对账单按当前时间范围导出（期间即所选窗口） -->
        <el-button :loading="statement.loading" @click="downloadStatementRun">
          {{ $t('nasub.users.statement') }}
        </el-button>
      </div>
      <el-table v-loading="payments.loading" :data="payments.rows" size="small">
        <!-- 展开明细：这笔结账覆盖了哪些渠道（面额/折扣/应付/窗口），可回溯 -->
        <el-table-column type="expand">
          <template #default="{ row }">
            <div v-if="row.items?.length" class="items-detail">
              <div class="items-detail-title">{{ $t('nasub.users.itemsTitle') }}</div>
              <el-table :data="row.items" size="small" border>
                <el-table-column label="#" prop="channelId" width="70" />
                <el-table-column :label="$t('nasub.channels.pool')" prop="pool" min-width="100" show-overflow-tooltip />
                <el-table-column :label="$t('nasub.channels.template')" prop="template" min-width="120" show-overflow-tooltip />
                <el-table-column :label="$t('nasub.users.face')" width="95">
                  <template #default="{ r }: { r: SettlementItemRow }">{{ r.faceUsd.toFixed(4) }}</template>
                </el-table-column>
                <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
                  <template #default="{ r }: { r: SettlementItemRow }">{{ r.rate }}</template>
                </el-table-column>
                <el-table-column :label="$t('nasub.users.payable')" width="100">
                  <template #default="{ r }: { r: SettlementItemRow }">{{ r.payableUsd.toFixed(4) }}</template>
                </el-table-column>
                <el-table-column :label="$t('nasub.settlementLog.window')" min-width="200">
                  <template #default="{ r }: { r: SettlementItemRow }">
                    {{ fmtMinute(r.windowStart * 1000) }} ~ {{ fmtMinute(r.windowEnd * 1000) }}
                  </template>
                </el-table-column>
              </el-table>
            </div>
            <div v-else class="form-hint items-detail">
              {{ $t('nasub.users.noItems') }}
            </div>
          </template>
        </el-table-column>
        <!-- 时间为期间口径：补记的款显示它自己的期间时间 -->
        <el-table-column :label="$t('nasub.logs.time')" min-width="140">
          <template #default="{ row }">{{ fmtMinute(row.paidAt || row.createdAt) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.users.amount')" min-width="160">
          <template #default="{ row }">
            <div class="amt-stack">
              <span :class="{ 'amt-reversal': row.reversesId > 0 }">{{ netOf(row).toFixed(4) }}</span>
              <el-tag v-if="row.reversesId > 0" size="small" type="danger" disable-transitions class="rev-tag">
                {{ $t('nasub.users.reversedTag') }}#{{ row.reversesId }}
              </el-tag>
              <el-tag v-else-if="row.reversed > 0" size="small" type="warning" disable-transitions class="rev-tag">
                {{ $t('nasub.settlementLog.reversedMark') }} {{ (-row.reversed).toFixed(2) }}
              </el-tag>
              <el-tag v-if="isBackfilled(row)" size="small" type="info" disable-transitions class="rev-tag">
                {{ $t('nasub.settlementLog.backfillMark') }}
              </el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.users.note')" prop="note" min-width="160" show-overflow-tooltip />
        <el-table-column :label="$t('nasub.users.actions')" min-width="70">
          <template #default="{ row }">
            <el-button
              v-if="!row.reversesId && row.amountUsd > 0"
              v-permisaction="['nasub:users:settle']"
              link
              type="danger"
              @click="openReverse(row)"
            >{{ $t('nasub.users.reverse') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
      <Pagination
        v-show="payments.total > 0"
        :total="payments.total"
        :page="payments.page"
        :limit="payments.pageSize"
        @pagination="onPaymentsPage"
      />
      <div class="payments-total">
        {{ $t('nasub.users.paymentsTotal') }}: {{ payments.sumUsd.toFixed(4) }}
        <span class="form-hint">（{{ $t('nasub.settlementLog.windowSumHint') }}）</span>
      </div>
    </el-dialog>

    <!-- 冲销：负数金额 + 指向原行；append-only，已结读 SUM 自动净额化 -->
    <el-dialog v-model="reverse.visible" :title="$t('nasub.users.reverseTitle')" width="440px" :close-on-click-modal="false">
      <div class="form-hint reverse-of">
        {{ $t('nasub.users.reverseOf', { id: reverse.ofId, amount: reverse.ofAmount }) }}
      </div>
      <el-form :model="reverse.model" label-width="auto">
        <el-form-item :label="$t('nasub.users.amount')" required>
          <el-input-number v-model="reverse.model.amountUsd" :max="0" :min="-1e12" :precision="6" :step="10" />
          <div class="form-hint">{{ $t('nasub.users.reverseHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.note')">
          <el-input v-model="reverse.model.note" type="textarea" maxlength="200" show-word-limit />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="reverse.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="danger" :loading="reverse.loading" @click="reverseRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import Pagination from '@/components/Pagination/index.vue'
import { useTable } from '@/composables'
import {
  listSuppliers, createSupplier, recordSettlement, listSettlements,
  issueProof, downloadStatement, listSettleItems, listPoolNames, listTemplates,
  type SettlementRow, type SettlementItemRow, type SupplierView, type TemplateItem,
  type SettleItemsResp
} from '@/api/nasub'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubUsers' })

const { t } = useI18n()

// ── The list（服务端分页；账号/昵称模糊匹配） ──────────────────────
const table = useTable<SupplierView, { username?: string; nickName?: string }>({
  api: q => listSuppliers({
    username: q.username || undefined,
    nick_name: q.nickName || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'userId',
  defaultQuery: () => ({ username: undefined, nickName: undefined })
})

// ── 创建供应商（建号+角色+档案一步） ──────────────────────────────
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
    await createSupplier({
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

// ── 登记结账（弹窗内嵌对账上下文；金额为增量，预填待结） ──────────
const settle = reactive({
  visible: false, loading: false, userId: 0,
  model: { amountUsd: 0, note: '', paidAt: undefined as string | undefined }
})
// 按渠道勾选结算：默认全选，金额随勾选的应付合计联动
const settleItems = ref<SettleItemsResp | null>(null)
const itemsTable = ref()
const checkedRows = ref<SettlementItemRow[]>([])
// 弹窗渠道表：过滤 + 服务端分页；勾选跨页保留（reserve-selection）
const itemRows = computed(() => settleItems.value?.channels ?? [])
const itemQuery = reactive({
  name: '', poolId: undefined as number | undefined, templateId: undefined as number | undefined,
  page: 1, pageSize: 10
})
const checkedPayable = computed(() =>
  checkedRows.value.reduce((s, r) => s + Number(r.payableUsd || 0), 0))
const checkedRemaining = checkedPayable
const onItemsSel = (rows: SettlementItemRow[]) => { checkedRows.value = rows }
const searchItems = () => {
  itemQuery.page = 1
  void loadItems()
}
const onItemsPage = ({ page, limit }: { page: number; limit: number }) => {
  itemQuery.page = page
  itemQuery.pageSize = limit
  void loadItems()
}
const loadItems = async(): Promise<SettleItemsResp | null> => {
  if (!settle.userId) return null
  const res = await listSettleItems(settle.userId, {
    name: itemQuery.name || undefined,
    poolId: itemQuery.poolId || undefined,
    templateId: itemQuery.templateId || undefined,
    pageIndex: itemQuery.page, pageSize: itemQuery.pageSize
  })
  settleItems.value = res.data ?? null
  return settleItems.value
}
// 过滤下拉数据：号池 + 模板（模板接口管理员可用；失败静默退化）
const poolFilter = ref<{ id: number; name: string }[]>([])
const templateFilter = ref<TemplateItem[]>([])
onMounted(async() => {
  try {
    const [poolsRes, tplRes] = await Promise.all([listPoolNames(), listTemplates({ pageIndex: 1, pageSize: 100 })])
    poolFilter.value = poolsRes.data ?? []
    templateFilter.value = tplRes.data?.list ?? []
  } catch {
    // interceptor 已提示；过滤下拉留空
  }
})

const openSettle = async(row: SupplierView) => {
  settle.userId = row.userId
  settle.model = { amountUsd: 0, note: '', paidAt: undefined }
  settle.visible = true
  settleConfirm.visible = false
  settleItems.value = null
  checkedRows.value = []
  itemQuery.name = ''
  itemQuery.poolId = undefined
  itemQuery.templateId = undefined
  itemQuery.page = 1
  try {
    // 渠道表（第一页）：该供应商的全部渠道，每渠道带各自水位与剩余结款
    const loaded = await loadItems()
    if ((loaded?.channels?.length ?? 0) > 0) {
      await nextTick()
      // 默认全选（本页）
      itemsTable.value?.toggleAllSelection()
    }
  } catch {
    // interceptor 已提示；弹窗仍可手工录金额
  }
}

// ── 第二步：结算确认（金额自动 = 勾选剩余结款合计，允许修改） ──────
const settleConfirm = reactive({
  visible: false, channelCount: 0,
  autoAmount: 0
})
const openSettleConfirm = () => {
  settleConfirm.channelCount = checkedRows.value.length
  settleConfirm.autoAmount = Number(checkedRemaining.value.toFixed(6))
  settle.model.amountUsd = Number(checkedRemaining.value.toFixed(6))
  settleConfirm.visible = true
}

// proof：与上号同一套一次性凭证（后端 settlement.save）
const proof = reactive({
  visible: false, password: '', loading: false, token: '',
  after: null as null | (() => void)
})
const withProof = (run: () => void) => {
  proof.password = ''
  proof.token = ''
  proof.after = run
  proof.visible = true
}
const proofRun = async() => {
  proof.loading = true
  try {
    const res = await issueProof({ purpose: 'settlement.save', password: proof.password })
    proof.token = (res.data as unknown as { proof: string }).proof
    proof.visible = false
    proof.after?.()
  } finally {
    proof.loading = false
  }
}

const settleRun = () => withProof(async() => {
  settle.loading = true
  try {
    await recordSettlement(settle.userId, {
      amountUsd: settle.model.amountUsd,
      note: settle.model.note,
      paidAt: settle.model.paidAt ? Number(settle.model.paidAt) : undefined,
      channelIds: checkedRows.value.map(r => r.channelId)
    }, proof.token)
    ElMessage.success(t('common.addSuccess'))
    settle.visible = false
    await table.getList()
  } finally {
    settle.loading = false
  }
})

// ── 结账记录（该供应商的全部流水，时间过滤 + 分页） ────────────────
const day = 86400
const payments = reactive<{
  visible: boolean; loading: boolean; rows: SettlementRow[]; total: number; sumUsd: number
  page: number; pageSize: number; range: [string, string]; userId: number
}>({
  visible: false, loading: false, rows: [], total: 0, sumUsd: 0,
  page: 1, pageSize: 10, range: ['0', '0'], userId: 0
})
const paymentsWho = ref('')

const paymentsTitle = computed(() => {
  const who = paymentsWho.value
  return who ? `${t('nasub.users.payments')} · ${who}` : t('nasub.users.payments')
})

// 净额 = 金额 − 已冲销合计；补记 = 期间时间 ≠ 录入时间
const netOf = (row: SettlementRow) => Number(row.amountUsd || 0) - Number(row.reversed || 0)
const isBackfilled = (row: SettlementRow) =>
  Number(row.paidAt || 0) > 0 && Math.abs(Number(row.paidAt) - Number(row.createdAt)) >= 60

/** Timestamp to the minute -- settlement times are recorded to the minute. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

const openPayments = (row: SupplierView) => {
  paymentsWho.value = row.username
  payments.userId = row.userId
  payments.range = [String(Math.floor(Date.now() / 1000 - 30 * day)), String(Math.floor(Date.now() / 1000))]
  payments.visible = true
  searchPayments()
}

const searchPayments = () => {
  payments.page = 1
  void loadPayments()
}

const onPaymentsPage = ({ page, limit }: { page: number; limit: number }) => {
  payments.page = page
  payments.pageSize = limit
  void loadPayments()
}

const loadPayments = async() => {
  if (!payments.userId || payments.loading) return
  payments.loading = true
  try {
    const res = await listSettlements(payments.userId, {
      start: payments.range[0], end: payments.range[1],
      pageIndex: payments.page, pageSize: payments.pageSize
    })
    payments.rows = res.data?.list ?? []
    payments.total = res.data?.count ?? 0
  } catch {
    // reported by the interceptor; show the empty table
    payments.rows = []
    payments.total = 0
  } finally {
    payments.loading = false
  }
}

// ── 对账单导出（按弹窗当前时间范围） ─────────────────────────────
const statement = reactive({ loading: false })
const downloadStatementRun = async() => {
  if (!payments.userId || statement.loading) return
  statement.loading = true
  try {
    const blob = await downloadStatement(payments.userId, {
      start: Number(payments.range[0]), end: Number(payments.range[1])
    })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `statement-${paymentsWho.value}-${Math.floor(Date.now() / 1000)}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch(e) {
    // no shared interceptor on the blob path; the message is ours to show
    ElMessage.error(e instanceof Error && e.message ? e.message : String(e))
  } finally {
    statement.loading = false
  }
}

// ── 冲销（负数金额 + reversesId；全额预填，可改部分冲销） ──────────
const reverse = reactive({
  visible: false, loading: false, userId: 0, ofId: 0, ofAmount: 0,
  model: { amountUsd: 0, note: '' }
})
const openReverse = (row: SettlementRow) => {
  reverse.userId = payments.userId
  reverse.ofId = row.id
  reverse.ofAmount = Number(row.amountUsd || 0)
  reverse.model = { amountUsd: -reverse.ofAmount, note: `${t('nasub.users.reversedTag')} #${row.id}` }
  reverse.visible = true
}
const reverseRun = () => withProof(async() => {
  reverse.loading = true
  try {
    await recordSettlement(reverse.userId, {
      amountUsd: reverse.model.amountUsd,
      note: reverse.model.note,
      reversesId: reverse.ofId
    }, proof.token)
    ElMessage.success(t('common.addSuccess'))
    reverse.visible = false
    await Promise.all([loadPayments(), table.getList()])
  } finally {
    reverse.loading = false
  }
})
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.5; }

.recon-card { margin-bottom: 16px; }

// 待结：欠款醒目，负数（预付结余）弱化为警示色
.pend-due { color: var(--el-color-danger); font-weight: 500; }

.pend-negative { color: var(--el-color-warning); }

// 冲销行金额与标签
.amt-reversal { color: var(--el-color-danger); }

.rev-tag { margin-left: 6px; }

.reverse-of { margin-bottom: 12px; }

// 结账明细回溯
.items-detail { padding: 6px 12px 10px 24px; }

.items-detail-title {
  margin-bottom: 6px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

// 按渠道勾选结算
.items-box {
  margin-bottom: 14px;
  padding: 8px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 4px;
}

.items-toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 6px;
}

.items-degraded { margin-top: 6px; }

.payments-total {
  margin-top: 10px;
  font-size: 13px;
  text-align: right;
}
</style>
