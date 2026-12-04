<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="userId" :actions-width="210">
          <template #search>
            <el-form-item :label="$t('nasub.users.username')">
              <el-input v-model="table.query.username" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.users.nickName')">
              <el-input v-model="table.query.nickName" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.users.level')">
              <el-select v-model="table.query.level" clearable class="level-select">
                <el-option :value="1" :label="$t('nasub.users.level1')" />
                <el-option :value="2" :label="$t('nasub.users.level2')" />
                <el-option :value="3" :label="$t('nasub.users.level3')" />
              </el-select>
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
          <el-table-column :label="$t('nasub.users.level')" min-width="100">
            <template #default="{ row }">
              <el-tag :type="levelTag(row.level)" size="small" disable-transitions>{{ levelText(row.level) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.madeAt')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.channels')" prop="channels" min-width="90" />
          <!-- 已用/待结与对账同口径（含软删渠道）：在列表上就能排序盯住欠款 -->
          <el-table-column :label="$t('nasub.users.used')" min-width="110">
            <template #default="{ row }">{{ Number(row.used ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.settlement')" min-width="110">
            <template #default="{ row }">{{ Number(row.settlement ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.pending')" min-width="110">
            <template #default="{ row }">
              <el-tooltip v-if="row.pending < 0" :content="$t('nasub.users.paidAhead')" placement="top">
                <span class="pend-negative">{{ row.pending.toFixed(5) }}</span>
              </el-tooltip>
              <span v-else :class="{ 'pend-due': row.pending > 0 }">{{ row.pending.toFixed(5) }}</span>
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <!-- 修改：昵称/密码/类型（含子供应商——其昵称与密码也可在此纠正） -->
            <el-button
              v-permisaction="['nasub:users:update']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
            <!-- 子供应商的账归结到其总代（结算行记在总代名下）：不给结算入口 -->
            <template v-if="row.level !== 3">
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
            <span v-else class="sub-hint">{{ $t('nasub.users.settledByMaster') }}</span>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.users.makeHint') }}</el-alert>

    <!-- Create a supplier: the account, the workspace role and the profile in
         one step -- no detour through sys-user first. 类型选总代时赋
         nasub_portal_master 角色，可发展子供应商；子供应商由总代自建。 -->
    <el-dialog v-model="make.visible" :title="$t('nasub.users.createTitle')" width="440px" :close-on-click-modal="false">
      <el-form :model="make.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.level')" required>
          <el-radio-group v-model="make.model.level">
            <el-radio :value="1">{{ $t('nasub.users.level1') }}</el-radio>
            <el-radio :value="2">{{ $t('nasub.users.level2') }}</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.username')" required>
          <el-input v-model="make.model.username" maxlength="64" />
        </el-form-item>
        <el-form-item :label="$t('nasub.proof.password')" required>
          <el-input v-model="make.model.password" type="password" show-password maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="make.model.nickName" maxlength="128" />
        </el-form-item>
        <div class="form-hint">{{ make.model.level === 2 ? $t('nasub.users.createMasterHint') : $t('nasub.users.createHint') }}</div>
      </el-form>
      <template #footer>
        <el-button @click="make.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="make.loading" :disabled="!makeReady" @click="makeRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- Edit a supplier: the nickname, an optional password reset and the tier.
         类型 1↔2 互转换工作台角色（供应商 ↔ 总代）；子供应商的类型不可改
         （归属其总代），昵称与密码仍可在此纠正。 -->
    <el-dialog v-model="edit.visible" :title="$t('common.edit')" width="440px" :close-on-click-modal="false">
      <el-form :model="edit.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.username')">
          <el-input :model-value="edit.model.username" disabled />
        </el-form-item>
        <el-form-item v-if="edit.model.level !== 3" :label="$t('nasub.users.level')">
          <el-radio-group v-model="edit.model.level">
            <el-radio :value="1">{{ $t('nasub.users.level1') }}</el-radio>
            <el-radio :value="2">{{ $t('nasub.users.level2') }}</el-radio>
          </el-radio-group>
          <div class="form-hint">{{ $t('nasub.users.levelChangeHint') }}</div>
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

    <!-- 第一步：登记结账 — 该供应商家族全部未结算的每日账单（日期/渠道/
         模板/站点/面额/折扣/应付），多选要结的账单。应付 = 冻结面额 × 冻结
         折扣，与列表待结同口径。1020px：九列合计约 900px，窄了会横向滚动
         把勾选框挤出可视区 -->
    <el-dialog v-model="settle.visible" :title="$t('nasub.users.settle')" width="1020px" top="5vh" :close-on-click-modal="false">
      <div class="items-box">
        <!-- 过滤条：名称/站点/模板，改变即回第一页重查 -->
        <div class="items-toolbar">
          <el-input
            v-model="itemQuery.name"
            clearable
            :placeholder="$t('nasub.users.name')"
            class="filter-name"
            @change="searchItems"
          />
          <el-select v-model="itemQuery.poolId" clearable filterable :placeholder="$t('nasub.channels.pool')" class="filter-select" @change="onItemsPoolChange">
            <el-option v-for="p in poolOptions" :key="p.id" :value="p.id" :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`" />
          </el-select>
          <el-select v-model="itemQuery.templateId" clearable filterable :placeholder="$t('nasub.channels.template')" class="filter-select" @change="searchItems">
            <el-option v-for="tp in templateOptions" :key="tp.id" :value="tp.id" :label="tp.name" />
          </el-select>
        </div>
        <div class="items-toolbar">
          <span class="form-hint">
            {{ $t('nasub.users.checkedOf', { checked: checkedRows.length, total: settleItems?.count ?? 0 }) }}
            · {{ $t('nasub.users.remaining') }} {{ checkedRemaining.toFixed(5) }}
          </span>
        </div>
        <el-table
          ref="itemsTable"
          :data="itemRows"
          row-key="billId"
          size="small"
          max-height="300"
          @selection-change="onItemsSel"
        >
          <!-- reserve-selection：跨页保留勾选 -->
          <el-table-column type="selection" width="42" reserve-selection />
          <el-table-column :label="$t('nasub.bills.date')" width="100">
            <template #default="{ row }">{{ row.billDate }}</template>
          </el-table-column>
          <el-table-column label="#" prop="channelId" width="70" />
          <el-table-column :label="$t('nasub.users.channelName')" prop="name" min-width="150" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.channels.template')" prop="template" min-width="110" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.channels.pool')" prop="pool" min-width="100" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.face')" width="95">
            <template #default="{ row }">{{ Number(row.faceUsd ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
            <template #default="{ row }">{{ row.rate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.remaining')" width="105">
            <template #default="{ row }">{{ row.payableUsd.toFixed(5) }}</template>
          </el-table-column>
        </el-table>
        <!-- 服务端分页常驻显示：与各列表页一致，勾选跨页保留 -->
        <Pagination
          :total="settleItems?.count ?? 0"
          :page="itemQuery.page"
          :limit="itemQuery.pageSize"
          @pagination="onItemsPage"
        />
      </div>
      <template #footer>
        <span class="form-hint settle-footer-hint">
          {{ $t('nasub.users.checkedOf', { checked: checkedRows.length, total: settleItems?.count ?? 0 }) }}
          · {{ $t('nasub.users.remaining') }} {{ checkedRemaining.toFixed(5) }}
        </span>
        <el-button @click="settle.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button
          type="primary"
          :disabled="checkedRows.length === 0"
          @click="openSettleConfirm"
        >{{ $t('nasub.users.settleSelected') }}</el-button>
      </template>
    </el-dialog>

    <!-- 第二步：结算确认 — 消耗/面额 + 汇率 → 支付金额（自动 = 面额 ÷ 汇率，
         两位小数，允许修改），proof 后提交 -->
    <el-dialog v-model="settleConfirm.visible" :title="$t('nasub.users.settleSelected')" width="480px" :close-on-click-modal="false">
      <el-descriptions :column="2" border size="small" class="recon-card">
        <el-descriptions-item :label="$t('nasub.users.settleChannels')">
          {{ settleConfirm.channelCount }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.channels.usedQuota')">
          {{ checkedFace.toFixed(5) }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.users.face')" :span="2">
          {{ settleConfirm.autoAmount.toFixed(5) }}
        </el-descriptions-item>
      </el-descriptions>
      <el-form :model="settle.model" label-width="auto">
        <el-form-item :label="$t('nasub.users.exchangeRate')" required>
          <el-input-number
            v-model="settle.model.exchangeRate"
            :min="0.0001"
            :max="10000"
            :precision="4"
            :step="0.1"
            class="rate-input"
          />
          <div class="form-hint">{{ $t('nasub.users.exchangeRateHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.payAmount')" required>
          <el-input-number v-model="settle.model.amountUsd" :min="0" :max="1e12" :precision="2" :step="100" />
          <el-button link type="primary" @click="applyAutoPayment">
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

    <!-- proof 弹窗：登记结账动的是钱，与上号同一道密码二次验证（会话窗口内复用） -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />

    <!-- All recorded payments of one supplier, newest first, with a date
         filter and paging; the total follows the filter. 布局与「渠道模板」弹窗
         同款 ProTable：搜索卡片（时间范围 + 重置/搜索右对齐）+ 表格卡片。 -->
    <el-dialog v-model="payments.visible" :title="paymentsTitle" width="960px" top="6vh">
      <el-row :gutter="16">
        <el-col :span="24" :xs="24">
          <ProTable :table="paymentsTable" row-key="id">
            <template #search>
              <el-form-item :label="$t('nasub.settlementLog.time')" class="is-wide">
                <el-date-picker v-model="payments.range" type="datetimerange" value-format="X" :clearable="false" />
              </el-form-item>
            </template>

            <!-- 消耗/面额/汇率随行冻结（面额 = 面额×折扣之和；支付金额 = 面额 ÷ 汇率，
                 两位小数）；列宽全部 min-width 弹性分配，避免失衡；旧数据未记则显示 — -->
            <el-table-column :label="$t('nasub.users.time')" min-width="150">
              <template #default="{ row }">
                <el-link type="primary" :underline="false" class="time-link" @click="openDetail(row)">
                  {{ fmtMinute((row.paidAt || row.createdAt) * 1000) }}
                </el-link>
              </template>
            </el-table-column>
            <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="110">
              <template #default="{ row }">{{ row.usedUsd > 0 ? Number(row.usedUsd).toFixed(5) : '—' }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.users.face')" min-width="110">
              <template #default="{ row }">{{ row.settleUsd > 0 ? Number(row.settleUsd).toFixed(5) : '—' }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.users.exchangeRate')" min-width="90">
              <template #default="{ row }">{{ row.exchangeRate > 0 ? row.exchangeRate : '—' }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.users.payAmount')" min-width="120">
              <template #default="{ row }">
                <div class="amt-stack">
                  <span :class="{ 'amt-reversal': row.reversesId > 0 }">{{ netOf(row).toFixed(2) }}</span>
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
          </ProTable>

          <!-- 窗口合计：当前筛选（全部行）的净结额 -->
          <div class="payments-total">
            {{ $t('nasub.users.paymentsTotal') }}: {{ paymentsSumUsd.toFixed(5) }}
            <span class="form-hint">（{{ $t('nasub.settlementLog.windowSumHint') }}）</span>
          </div>
        </el-col>
      </el-row>
    </el-dialog>

    <!-- 结账明细弹窗：这笔结账覆盖了哪些渠道——哪个渠道、哪一天、按什么
         折扣结算了多少（账单口径行带账单日期；旧冻结明细无日期，退回窗口）。
         由流水行的时间点击打开（替代原下拉展开）。 -->
    <el-dialog v-model="detail.visible" :title="detailTitle" width="1020px" top="8vh">
      <div v-if="detail.row">
        <el-descriptions :column="2" border size="small" class="detail-desc">
          <el-descriptions-item :label="$t('nasub.users.time')">
            {{ fmtMinute((detail.row.paidAt || detail.row.createdAt) * 1000) }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.payAmount')" :span="2">
            {{ netOf(detail.row).toFixed(2) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="detail.row.usedUsd > 0" :label="$t('nasub.channels.usedQuota')">
            {{ Number(detail.row.usedUsd || 0).toFixed(5) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="detail.row.settleUsd > 0" :label="$t('nasub.users.face')">
            {{ Number(detail.row.settleUsd || 0).toFixed(5) }}
          </el-descriptions-item>
          <el-descriptions-item v-if="detail.row.exchangeRate > 0" :label="$t('nasub.users.exchangeRate')">
            {{ detail.row.exchangeRate }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.note')" :span="2">
            {{ detail.row.note || '—' }}
          </el-descriptions-item>
        </el-descriptions>
        <div v-if="detail.row.items?.length" class="items-detail">
          <el-table :data="detailPaged" size="small" border>
            <el-table-column v-if="detailHasBillDate" :label="$t('nasub.bills.date')" prop="billDate" width="110" />
            <el-table-column label="#" prop="channelId" width="70" />
            <el-table-column :label="$t('nasub.users.channelName')" prop="name" min-width="150" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.channels.template')" prop="template" min-width="120" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.channels.pool')" prop="pool" min-width="100" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.users.face')" width="95">
              <template #default="{ row: r }">{{ Number(r.faceUsd ?? 0).toFixed(5) }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
              <template #default="{ row: r }">{{ r.rate }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.users.remaining')" width="110">
              <template #default="{ row: r }">{{ Number(r.payableUsd ?? 0).toFixed(5) }}</template>
            </el-table-column>
            <el-table-column v-if="!detailHasBillDate" :label="$t('nasub.settlementLog.window')" min-width="180">
              <template #default="{ row: r }">
                {{ r.windowStart ? fmtMinute(r.windowStart * 1000) : '—' }} ~ {{ fmtMinute(r.windowEnd * 1000) }}
              </template>
            </el-table-column>
          </el-table>
          <!-- items 是随行冻结的快照（前端分页）：渠道多时几十条，不分页会把弹窗撑出屏幕 -->
          <el-pagination
            v-model:current-page="detailPage"
            v-model:page-size="detailPageSize"
            :page-sizes="[10, 20, 50]"
            :total="detailItems.length"
            layout="total, sizes, prev, pager, next"
            class="detail-pager"
          />
        </div>
        <div v-else class="form-hint items-detail">
          {{ $t('nasub.users.noItems') }}
        </div>
      </div>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import Pagination from '@/components/Pagination/index.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useTable, useProof } from '@/composables'
import {
  listSuppliers, createSupplier, updateSupplier, recordSettlement, listSettlements,
  listSettleItems, listPoolNames, listTemplates,
  type SettlementRow, type SettlementItemRow, type SupplierView,
  type SettleBillRow, type SettleBillsResp, type TemplateItem
} from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubUsers' })

const { t } = useI18n()

// ── The list（服务端分页；账号/昵称模糊匹配 + 类型筛选） ────────────
const table = useTable<SupplierView, { username?: string; nickName?: string; level?: number }>({
  api: q => listSuppliers({
    username: q.username || undefined,
    nick_name: q.nickName || undefined,
    level: q.level || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'userId',
  defaultQuery: () => ({ username: undefined, nickName: undefined, level: undefined })
})

// ── 供应商类型：1 供应商 / 2 总代 / 3 子供应商（0 = 旧数据按供应商读）──
const levelText = (level: number) =>
  t(level === 2 ? 'nasub.users.level2' : level === 3 ? 'nasub.users.level3' : 'nasub.users.level1')
const levelTag = (level: number) => (level === 2 ? 'warning' : level === 3 ? 'info' : 'primary')

// ── 创建供应商（建号+角色+档案一步；类型 1 供应商 / 2 总代） ────────
const make = reactive({
  visible: false, loading: false,
  model: { username: '', password: '', nickName: '', level: 1 }
})
const makeReady = computed(() =>
  make.model.username.trim().length >= 3 &&
  make.model.password.length >= 6 &&
  make.model.nickName.trim() !== '')

const openCreate = () => {
  make.model = { username: '', password: '', nickName: '', level: 1 }
  make.visible = true
}

const makeRun = async() => {
  make.loading = true
  try {
    await createSupplier({
      username: make.model.username.trim(),
      password: make.model.password,
      nickName: make.model.nickName.trim(),
      level: make.model.level
    })
    ElMessage.success(t('common.addSuccess'))
    make.visible = false
    await table.getList()
  } finally {
    make.loading = false
  }
}

// ── 修改供应商（昵称/密码可选/类型 1↔2；子供应商只改昵称与密码） ─────
const edit = reactive({
  visible: false, loading: false,
  model: { id: 0, username: '', nickName: '', password: '', level: 1 }
})
// 打开时类型带上当前层级（level 3 行的类型项隐藏、提交固定 0 = 不变）
const editReady = computed(() =>
  edit.model.nickName.trim() !== '' &&
  (edit.model.password === '' || edit.model.password.length >= 6))

const openEdit = (row: SupplierView) => {
  edit.model = {
    id: row.userId,
    username: row.username,
    nickName: row.nickName,
    password: '',
    level: row.level === 2 ? 2 : row.level === 3 ? 3 : 1
  }
  edit.visible = true
}

const editRun = async() => {
  edit.loading = true
  try {
    await updateSupplier(edit.model.id, {
      nickName: edit.model.nickName.trim(),
      password: edit.model.password || undefined,
      level: edit.model.level === 3 ? 0 : edit.model.level
    })
    ElMessage.success(t('common.editSuccess'))
    edit.visible = false
    await table.getList()
  } finally {
    edit.loading = false
  }
}

// ── 登记结账（按每日账单勾选；应付 = 冻结面额 × 冻结折扣） ──────────
const settle = reactive({
  visible: false, loading: false, userId: 0,
  model: {
    amountUsd: 0, note: '', paidAt: undefined as string | undefined,
    // 美元兑人民币汇率（默认 6.7）：支付金额 = 结算金额合计 ÷ 汇率
    exchangeRate: 6.7
  }
})
// 按账单勾选结算：默认全选，金额随勾选的应付合计联动
const settleItems = ref<SettleBillsResp | null>(null)
const itemsTable = ref()
const checkedRows = ref<SettleBillRow[]>([])
// 弹窗账单表：过滤 + 服务端分页；勾选跨页保留（reserve-selection）
const itemRows = computed(() => settleItems.value?.bills ?? [])
const itemQuery = reactive({
  name: '', poolId: undefined as number | undefined, templateId: undefined as number | undefined,
  page: 1, pageSize: 10
})
const checkedPayable = computed(() =>
  checkedRows.value.reduce((s, r) => s + Number(r.payableUsd || 0), 0))
const checkedRemaining = checkedPayable
// 面额合计（美元，面额口径）：随流水冻结，回溯时与汇率一起还原换算
const checkedFace = computed(() =>
  checkedRows.value.reduce((s, r) => s + Number(r.faceUsd || 0), 0))
const onItemsSel = (rows: SettleBillRow[]) => { checkedRows.value = rows }
/** 清空勾选：el-dialog 不销毁内容 + reserve-selection 会把上一轮勾选留到
 *  下次打开/过滤之后，计数与可见行对不上；每次打开、每次改过滤都从干净
 *  状态开始（翻页保留勾选不受影响，那是用户自己的选择）。 */
const clearItemsSelection = async() => {
  await nextTick()
  checkedRows.value = []
  itemsTable.value?.clearSelection()
}
const searchItems = () => {
  itemQuery.page = 1
  void clearItemsSelection()
  void loadItems()
}
const onItemsPage = ({ page, limit }: { page: number; limit: number }) => {
  itemQuery.page = page
  itemQuery.pageSize = limit
  void loadItems()
}
const loadItems = async(): Promise<SettleBillsResp | null> => {
  if (!settle.userId) return null
  const res = await listSettleItems(settle.userId, {
    name: itemQuery.name || undefined,
    pool_id: itemQuery.poolId || undefined,
    template_id: itemQuery.templateId || undefined,
    pageIndex: itemQuery.page, pageSize: itemQuery.pageSize
  })
  settleItems.value = res.data ?? null
  return settleItems.value
}
// 过滤下拉数据：站点 + 模板（模板接口管理员可用；失败静默退化）
const poolFilter = ref<{ id: number; name: string }[]>([])
const templateFilter = ref<TemplateItem[]>([])

/** 站点↔模板联动（与渠道页同规则，见 channel-filter-options）：模板只属于
 *  一个站点——选了站点，模板选项收窄到该站点的模板；选了模板，站点选项
 *  收窄到它所在的站点。模板按 id 去重（接口每页百条足够覆盖）。 */
const templateOptions = computed(() => {
  const poolId = itemQuery.poolId
  const list = poolId ? templateFilter.value.filter(tp => tp.poolId === poolId) : templateFilter.value
  const seen = new Map<number, string>()
  for (const tp of list) if (!seen.has(tp.id)) seen.set(tp.id, tp.name)
  return [...seen.entries()].map(([id, name]) => ({ id, name }))
})
const poolOptions = computed(() => {
  const tpl = itemQuery.templateId
    ? templateFilter.value.find(tp => tp.id === itemQuery.templateId)
    : undefined
  return tpl ? poolFilter.value.filter(p => p.id === tpl.poolId) : poolFilter.value
})

/** 换站点后已选模板不属于它就清掉（清空站点不动模板，模板可单独筛）；
 *  换模板由 searchItems 直接重查——站点选项随 poolOptions 自己收窄。 */
const onItemsPoolChange = () => {
  const poolId = itemQuery.poolId
  if (poolId && itemQuery.templateId &&
    !templateFilter.value.some(tp => tp.id === itemQuery.templateId && tp.poolId === poolId)) {
    itemQuery.templateId = undefined
  }
  searchItems()
}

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
  settle.model = { amountUsd: 0, note: '', paidAt: undefined, exchangeRate: 6.7 }
  settle.visible = true
  settleConfirm.visible = false
  settleItems.value = null
  checkedRows.value = []
  itemQuery.name = ''
  itemQuery.poolId = undefined
  itemQuery.templateId = undefined
  itemQuery.page = 1
  try {
    // 渠道表（第一页）：该供应商的全部渠道，每渠道带各自水位与剩余结款。
    // 打开即清空全部勾选：内容不随弹窗销毁且 reserve-selection 会留下上一
    // 轮的选择，旧的"默认全选"在重开时会把它反选掉（全选状态来回翻转）。
    await loadItems()
    await clearItemsSelection()
  } catch {
    // interceptor 已提示；弹窗仍可手工录金额
  }
}

// ── 第二步：结算确认（结算金额 = 勾选应付合计；支付金额 = 合计 ÷ 汇率，
//    汇率默认 6.7，金额允许修改） ────────────────────────────────────
const settleConfirm = reactive({
  visible: false, channelCount: 0,
  autoAmount: 0
})
// 自动支付金额：面额 ÷ 汇率（保留两位小数）
const autoPayment = computed(() => {
  const rate = Number(settle.model.exchangeRate) || 6.7
  return settleConfirm.autoAmount / rate
})
const applyAutoPayment = () => {
  settle.model.amountUsd = Number(autoPayment.value.toFixed(2))
}
// 汇率是自动金额的一部分：改汇率即按当前汇率重算（仍可手动再改）
watch(() => settle.model.exchangeRate, applyAutoPayment)

const openSettleConfirm = () => {
  settleConfirm.channelCount = checkedRows.value.length
  // 面额 = 所选账单的面额×折扣之和（结算金额合计，5 位精度）
  settleConfirm.autoAmount = Number(checkedRemaining.value.toFixed(5))
  settle.model.exchangeRate = 6.7
  applyAutoPayment()
  settleConfirm.visible = true
}

// proof：与上号同一套凭证（后端 settlement.save），会话窗口内复用
const { proof, withProof, proofRun } = useProof('settlement.save')

const settleRun = () => withProof(async token => {
  settle.loading = true
  try {
    await recordSettlement(settle.userId, {
      amountUsd: settle.model.amountUsd,
      usedUsd: Number(checkedFace.value.toFixed(5)),
      settleUsd: Number(checkedRemaining.value.toFixed(5)),
      exchangeRate: Number(settle.model.exchangeRate) || 6.7,
      note: settle.model.note,
      paidAt: settle.model.paidAt ? Number(settle.model.paidAt) : undefined,
      billIds: checkedRows.value.map(r => r.billId)
    }, token)
    ElMessage.success(t('common.addSuccess'))
    // 结算完成：两步弹窗都关掉（确认页不关会叠在列表上）
    settleConfirm.visible = false
    settle.visible = false
    await table.getList()
  } finally {
    settle.loading = false
  }
})

// ── 结账记录（该供应商的全部流水，时间过滤 + 分页） ────────────────
const day = 86400
const payments = reactive<{ visible: boolean; range: [string, string]; userId: number }>({
  visible: false, range: ['0', '0'], userId: 0
})
const paymentsWho = ref('')
const paymentsSumUsd = ref(0)

const paymentsTitle = computed(() => {
  const who = paymentsWho.value
  return who ? `${t('nasub.users.payments')} · ${who}` : t('nasub.users.payments')
})

// ProTable 驱动（服务端分页）：userId 与时间范围在打开时定，api 闭包读取
const paymentsTable = useTable<SettlementRow, Record<string, never>>({
  api: async q => {
    const res = await listSettlements(payments.userId, {
      start: payments.range[0], end: payments.range[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    paymentsSumUsd.value = Number(res.data?.sumUsd ?? 0)
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({}),
  immediate: false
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
  void paymentsTable.search()
}

// ── 结账明细弹窗（点击流水时间打开）：这笔结账覆盖了哪些渠道 ──────────
const detail = reactive<{ visible: boolean; row: SettlementRow | null }>({ visible: false, row: null })

// 明细渠道表前端分页：items 随流水冻结，量大时控制弹窗高度
const detailPage = ref(1)
const detailPageSize = ref(10)
const detailItems = computed<SettlementItemRow[]>(() => detail.row?.items ?? [])
const detailPaged = computed(() =>
  detailItems.value.slice((detailPage.value - 1) * detailPageSize.value, detailPage.value * detailPageSize.value)
)

const detailTitle = computed(() => {
  const row = detail.row
  const when = row ? fmtMinute((row.paidAt || row.createdAt) * 1000) : ''
  return `${t('nasub.users.itemsTitle')} · ${when}`
})

const openDetail = (row: SettlementRow) => {
  detail.row = row
  detailPage.value = 1
  detail.visible = true
}

// 明细行的口径标记：任一行带账单日期 = 账单口径（列头按图示展示
// 账单日期+结算金额）；否则是旧冻结明细（无日期，退回结算窗口）。
const detailHasBillDate = computed(() =>
  (detail.row?.items ?? []).some(it => !!it.billDate))
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.5; }

.recon-card { margin-bottom: 16px; }

// 汇率框不占整行（el-form-item 内默认会被 input-number 撑开）
.rate-input { width: 180px; }

// 待结：欠款醒目，负数（预付结余）弱化为警示色
.pend-due { color: var(--el-color-danger); font-weight: 500; }

.pend-negative { color: var(--el-color-warning); }

// 冲销行金额与标签
.amt-reversal { color: var(--el-color-danger); }

.rev-tag { margin-left: 6px; }

.time-link { font-weight: 500; }

.detail-desc { margin-bottom: 12px; }

// 结账明细回溯
.items-detail { margin-top: 12px; padding: 6px 12px 10px 8px; }

.detail-pager {
  justify-content: flex-end;
  margin-top: 10px;
}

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

// 弹窗过滤条：名称输入与两个下拉各占固定宽，避免 el-input 撑满整行
.filter-name { width: 180px; }

.filter-select { width: 180px; }

// 类型筛选下拉与子供应商行的「由总代代结」提示
.level-select { width: 140px; }

.sub-hint { color: var(--el-text-color-secondary); font-size: 12px; }

.settle-footer-hint { margin-right: 12px; }

.payments-total {
  margin-top: 10px;
  font-size: 13px;
  text-align: right;
}
</style>
