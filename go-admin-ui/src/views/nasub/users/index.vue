<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="userId" :actions-width="240">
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
            <!-- 状态筛选：默认只看正常账号（停用的换"停用"或清空看全部） -->
            <el-form-item :label="$t('nasub.users.statusCol')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.users.statusAll')" class="level-select">
                <el-option value="2" :label="$t('nasub.users.statusNormal')" />
                <el-option value="1" :label="$t('nasub.users.statusDisable')" />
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
          <el-table-column :label="$t('nasub.users.level')" min-width="120">
            <template #default="{ row }">
              <el-tag :type="levelTag(row.level)" size="small" disable-transitions>{{ levelText(row.level) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.channels')" prop="channels" min-width="90" />
          <!-- 总消耗 = 名下渠道的用量读数合计（美元，含软删——用量仍欠着），
               与对账单「全周期已用」同源；总代行是家族合计 -->
          <el-table-column :label="$t('nasub.users.usedCol')" min-width="110">
            <template #default="{ row }">{{ Number(row.usedUsd ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <!-- 启停：翻 sys_user.status——框架登录按 status='2' 过滤，停用即登录
               被拒；旧 JWT 由后端 ActiveGuard 兜住。确认后调用，失败自动回弹 -->
          <el-table-column :label="$t('nasub.users.statusCol')" width="80">
            <template #default="{ row }">
              <el-switch
                v-permisaction="['nasub:users:status']"
                :model-value="row.status === '2'"
                :before-change="() => toggleSupplierStatus(row)"
              />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.madeAt')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>

          <template #actions="{ row }">
            <!-- 渠道管理：弹窗看该供应商名下的上号批次（主表，总代由后端按
                 家族展开，与行的家族合计同口径）；点标识进子表渠道明细 -->
            <el-button link type="primary" @click="openSup(row)">
              {{ $t('nasub.users.channelManage') }}
            </el-button>
            <!-- 折扣：弹窗看该供应商在全部启用分组上的生效折扣，并可直接设
                 定/恢复分组价（管理员直调，动的是下一张账的计价）。子供应商
                 不显示：计价与折扣是总代/供应商层的事，子账号用量归结到其
                 总代结算（level 3） -->
            <el-button
              v-if="row.level !== 3"
              v-permisaction="['nasub:users:rates']"
              link
              type="primary"
              @click="openRates(row)"
            >{{ $t('nasub.users.rates') }}</el-button>
            <!-- 修改：昵称/密码/类型（含子供应商——其昵称与密码也可在此纠正） -->
            <el-button
              v-permisaction="['nasub:users:update']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
            <!-- 登记结账/结账记录：子供应商不显示（用量归结到其总代，家族
                 同一本账——收付款动作在总代/供应商行做）；此前子供应商也有
                 入口，账单勾自己名下的批次，现按子账号口径收掉 -->
            <el-button
              v-if="row.level !== 3"
              v-permisaction="['nasub:users:settle']"
              link
              type="primary"
              @click="openSettle(row)"
            >{{ $t('nasub.users.settle') }}</el-button>
            <el-button
              v-if="row.level !== 3"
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
         one step -- no detour through sys-user first. 类型选总代时赋
         nasub_portal_master 角色，可发展子供应商；子供应商由总代自建。 -->
    <el-dialog v-model="make.visible" :title="$t('nasub.users.createTitle')" width="440px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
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
        <el-form-item :label="$t('nasub.users.password')" required>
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
    <el-dialog v-model="edit.visible" :title="$t('common.edit')" width="440px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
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

    <!-- 第一步：登记结账 — 该供应商家族全部未结算的批次账单（上传批次 × 账单日：
         账单日期/批次/渠道分类/渠道分组/面额/折扣/结算金额），多选要结的账单。
         结算金额 = 出账时冻结的面额 × 折扣，与列表待结同口径。1000px：七列合计
         约 800px，窄了会横向滚动把勾选框挤出可视区 -->
    <el-dialog v-model="settle.visible" :title="$t('nasub.users.settle')" width="960px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
      <div class="items-box">
        <!-- 过滤条：批次标识/渠道分类/渠道分组，改变即回第一页重查 -->
        <div class="items-toolbar">
          <el-input
            v-model="itemQuery.label"
            clearable
            :placeholder="$t('nasub.channels.label')"
            class="filter-name"
            @change="searchItems"
          />
          <el-select v-model="itemQuery.type" clearable :placeholder="$t('nasub.upload.typePicker')" class="filter-select" @change="onItemsTypeChange">
            <el-option v-for="tp in typeOptions" :key="tp.value" :value="tp.value" :label="tp.label" />
          </el-select>
          <el-select v-model="itemQuery.groupId" clearable filterable :placeholder="$t('nasub.rates.group')" class="filter-select" @change="searchItems">
            <el-option v-for="g in groupOptions" :key="g.id" :value="g.id" :label="g.name" />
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
          <el-table-column :label="$t('nasub.bills.date')" width="105">
            <template #default="{ row }">
              <!-- 账单日点开渠道消耗明细（出账时冻结的逐渠道面额与结算金额）；
                   UTC 日切对供应商不直觉，悬停说明归属口径 -->
              <el-tooltip :content="$t('nasub.bills.utcHint')" placement="top">
                <el-link type="primary" :underline="false" class="time-link" @click="openBillDetail(row)">
                  {{ row.billDate }}
                </el-link>
              </el-tooltip>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.batch')" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">
              <span>{{ row.label }}</span>
              <span class="sub-id">#{{ row.supplyId }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.upload.typePicker')" width="120">
            <template #default="{ row }">{{ channelTypeOf(row.type).name }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.group')" prop="group" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.face')" width="110">
            <template #default="{ row }">{{ Number(row.faceUsd ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.rateCol')" width="130">
            <template #default="{ row }">
              {{ formatRate(row.rate) }}
              <!-- 冻结时点该分组有待审批折扣申请：本张按现价冻结，审批后自下一张账才变 -->
              <el-tag v-if="row.ratePending" size="small" type="warning" disable-transitions>
                {{ $t('nasub.users.ratePendingTag') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.remaining')" width="120">
            <template #default="{ row }">{{ Number(row.payableUsd ?? 0).toFixed(5) }}</template>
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

    <!-- 第二步：结算确认 — 勾选账单的面额/应付合计 + 汇率 → 支付金额（自动 =
         应付合计 ÷ 汇率，两位小数，允许修改）。消耗与面额随账单由服务端冻结，
         这里只展示勾选的合计 -->
    <el-dialog v-model="settleConfirm.visible" :title="$t('nasub.users.settleSelected')" width="560px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
      <el-descriptions :column="2" border size="small" class="recon-card">
        <el-descriptions-item :label="$t('nasub.users.settleBills')">
          {{ settleConfirm.billCount }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('nasub.users.face')">
          {{ checkedFace.toFixed(5) }}
        </el-descriptions-item>
        <!-- 结算金额 = 勾选应付合计（自动支付金额由它 ÷ 汇率算得）：与账单表的
             「结算金额」列同一口径、同一键——曾错标成「面额」，两步之间同一
             数字换名字，财务核对时无从对起 -->
        <el-descriptions-item :label="$t('nasub.users.remaining')" :span="2">
          {{ settleConfirm.autoAmount.toFixed(5) }}
        </el-descriptions-item>
      </el-descriptions>
      <div class="form-hint">{{ $t('nasub.users.amountHint') }}</div>
      <!-- 子行发起的登记：流水落在其总代名下，确认时说明去向 -->
      <div v-if="settle.level === 3" class="form-hint">{{ $t('nasub.users.settledByMasterHint') }}</div>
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

    <!-- All recorded payments of one supplier, newest first, with a date
         filter and paging; the total follows the filter. 布局与「渠道模板」弹窗
         同款 ProTable：搜索卡片（时间范围 + 重置/搜索右对齐）+ 表格卡片。 -->
    <el-dialog v-model="payments.visible" :title="paymentsTitle" width="960px" top="6vh" append-to-body class="ga-dlg">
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

            <!-- 窗口合计：当前筛选（全部行）的净结额。放 footer 槽里，跟分页
                 同一张数据卡片（settlement-log 页同款） -->
            <template #footer>
              <div v-if="paymentsTable.total > 0" class="payments-total">
                {{ $t('nasub.users.paymentsTotal') }}: {{ paymentsSumUsd.toFixed(5) }}
                <span class="form-hint">（{{ $t('nasub.settlementLog.windowSumHint') }}）</span>
              </div>
            </template>
          </ProTable>
        </el-col>
      </el-row>
    </el-dialog>

    <!-- 结账明细弹窗（流水行的时间点击打开）：共享组件
         SettlementDetailDialog——这笔结账覆盖了哪些批次账单；批次行的账单日
         可再展开渠道消耗明细（事件回页面自持的明细弹窗） -->
    <SettlementDetailDialog v-model:visible="detail.visible" :payment="detail.row" enable-bill-detail @bill-open="openDetailItem" />

    <!-- 账单渠道消耗明细弹窗（登记结账弹窗/结账明细的账单日点击打开） -->
    <SettleBillChannelsDialog v-model:visible="billDetail.visible" :user-id="billDetail.userId" :bill="billDetail.bill" />

    <!-- 名下批次弹窗（渠道管理）：与渠道管理页同一个主表面板
         （SuppliesPanel），数据按该供应商 user_id 收窄（总代含家族） -->
    <SupplierSuppliesDialog v-model:visible="sup.visible" :supplier="sup.supplier" />

    <!-- 折扣弹窗：该供应商在全部启用分组上的生效折扣 + 直调（设定/恢复分组价） -->
    <UserRatesDialog v-model:visible="rates.visible" :user="rates.user" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import Pagination from '@/components/Pagination/index.vue'
import SupplierSuppliesDialog from '@/components/nasub/SupplierSuppliesDialog.vue'
import SettlementDetailDialog from '@/components/nasub/SettlementDetailDialog.vue'
import SettleBillChannelsDialog from '@/components/nasub/SettleBillChannelsDialog.vue'
import UserRatesDialog, { type UserRatesTarget } from '@/components/nasub/UserRatesDialog.vue'
import { useTable } from '@/composables'
import { fmtMinute, formatRate } from '@/utils/format'
import { CHANNEL_TYPE_CATALOG, channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listSuppliers, createSupplier, updateSupplier, recordSettlement, listSettlements,
  listSettleItems, listChannelGroups, setSupplierStatus,
  type SettlementRow, type SettlementItemRow, type SupplierView,
  type SettleBillRow, type SettleBillsResp, type ChannelGroupItem
} from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubUsers' })

const { t } = useI18n()

// ── The list（服务端分页；账号/昵称模糊匹配 + 类型/状态筛选，默认只看正常）──
const table = useTable<SupplierView, { username?: string; nickName?: string; level?: number; status?: string }>({
  api: q => listSuppliers({
    username: q.username || undefined,
    nick_name: q.nickName || undefined,
    level: q.level || undefined,
    status: q.status || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'userId',
  defaultQuery: () => ({ username: undefined, nickName: undefined, level: undefined, status: '2' })
})

// ── 供应商类型：1 供应商 / 2 总代 / 3 子供应商（0 = 旧数据按供应商读）──
const levelText = (level: number) =>
  t(level === 2 ? 'nasub.users.level2' : level === 3 ? 'nasub.users.level3' : 'nasub.users.level1')
const levelTag = (level: number) => (level === 2 ? 'warning' : level === 3 ? 'info' : 'primary')

// ── 账号启停：翻 sys_user.status——框架登录按 status='2' 过滤，停用即登录
//    被拒；旧 JWT 由后端 ActiveGuard 兜住。before-change 里确认后调用，
//    resolve 才翻开关；失败/取消自动回弹（停自己由后端拒绝，文案见报错）。
const toggleSupplierStatus = async(row: SupplierView) => {
  const enable = row.status !== '2'
  const verb = enable ? t('nasub.users.statusEnable') : t('nasub.users.statusDisable')
  try {
    await ElMessageBox.confirm(
      t('nasub.users.statusConfirm', { name: row.username, verb }),
      verb, { type: 'warning' }
    )
  } catch {
    return false
  }
  try {
    await setSupplierStatus(row.userId, enable)
    ElMessage.success(enable ? t('nasub.users.statusOn') : t('nasub.users.statusOff'))
    table.getList()
    return true
  } catch {
    return false
  }
}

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

// ── 登记结账（按批次账单勾选；应付 = 出账时冻结的面额 × 折扣） ────────
const settle = reactive({
  visible: false, loading: false, userId: 0, level: 1,
  model: {
    amountUsd: 0, note: '', paidAt: undefined as string | undefined,
    // 美元兑人民币汇率（默认 6.7）：支付金额 = 应付合计 ÷ 汇率
    exchangeRate: 6.7
  }
})
// 按账单勾选结算：金额随勾选的应付合计联动
const settleItems = ref<SettleBillsResp | null>(null)
const itemsTable = ref()
const checkedRows = ref<SettleBillRow[]>([])
// 弹窗账单表：过滤 + 服务端分页；勾选跨页保留（reserve-selection）
const itemRows = computed(() => settleItems.value?.bills ?? [])
const itemQuery = reactive({
  label: '', type: undefined as number | undefined, groupId: undefined as number | undefined,
  page: 1, pageSize: 10
})
const checkedPayable = computed(() =>
  checkedRows.value.reduce((s, r) => s + Number(r.payableUsd || 0), 0))
const checkedRemaining = checkedPayable
// 面额合计（美元，面额口径）：确认页展示用（随流水冻结的值由服务端从账单算出）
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
    label: itemQuery.label.trim() || undefined,
    type: itemQuery.type || undefined,
    group_id: itemQuery.groupId || undefined,
    pageIndex: itemQuery.page, pageSize: itemQuery.pageSize
  })
  settleItems.value = res.data ?? null
  return settleItems.value
}
// 过滤下拉数据：渠道分类（类型目录）+ 渠道分组（接口失败静默退化为空）
const typeOptions = CHANNEL_TYPE_CATALOG.map(ct => ({ value: ct.id, label: ct.name }))
const groupFilter = ref<ChannelGroupItem[]>([])

// 分类筛选联动分组下拉：选了分类，分组只列该分类下的
const groupOptions = computed(() => {
  const type = itemQuery.type
  return type ? groupFilter.value.filter(g => g.channelType === type) : groupFilter.value
})

/** 换分类后已选分组不属于它就清掉（清空分类不动分组，分组可单独筛）；
 *  换分组由 searchItems 直接重查——分组选项随 groupOptions 自己收窄。 */
const onItemsTypeChange = () => {
  const type = itemQuery.type
  if (type && itemQuery.groupId &&
    !groupFilter.value.some(g => g.id === itemQuery.groupId && g.channelType === type)) {
    itemQuery.groupId = undefined
  }
  searchItems()
}

onMounted(async() => {
  try {
    const res = await listChannelGroups()
    groupFilter.value = res.data ?? []
  } catch {
    // interceptor 已提示；过滤下拉留空
  }
})

const openSettle = async(row: SupplierView) => {
  settle.userId = row.userId
  settle.level = row.level
  settle.model = { amountUsd: 0, note: '', paidAt: undefined, exchangeRate: 6.7 }
  settle.visible = true
  settleConfirm.visible = false
  settleItems.value = null
  checkedRows.value = []
  itemQuery.label = ''
  itemQuery.type = undefined
  itemQuery.groupId = undefined
  itemQuery.page = 1
  try {
    // 账单表（第一页）：该供应商家族的全部未结算批次账单。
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
  visible: false, billCount: 0,
  autoAmount: 0
})
// 自动支付金额：应付合计 ÷ 汇率（保留两位小数）
const autoPayment = computed(() => {
  const rate = Number(settle.model.exchangeRate) || 6.7
  return settleConfirm.autoAmount / rate
})
const applyAutoPayment = () => {
  settle.model.amountUsd = Number(autoPayment.value.toFixed(2))
}
// 汇率是自动金额的一部分：改汇率即按当前汇率重算（仍可手动再改）
watch(() => settle.model.exchangeRate, applyAutoPayment)

// 上次登记用的汇率（localStorage）：6.7 的默认值曾与真实汇率脱节且无人记得
// 改过——同一管理员第二次登记时带出上次的值。
const EXCHANGE_RATE_KEY = 'nasub.exchangeRate'
const lastExchangeRate = (): number => {
  const saved = Number(localStorage.getItem(EXCHANGE_RATE_KEY))
  return saved > 0 ? saved : 6.7
}

const openSettleConfirm = () => {
  settleConfirm.billCount = checkedRows.value.length
  // 应付合计 = 所选账单的面额×折扣之和（结算金额合计，5 位精度）
  settleConfirm.autoAmount = Number(checkedRemaining.value.toFixed(5))
  settle.model.exchangeRate = lastExchangeRate()
  applyAutoPayment()
  settleConfirm.visible = true
}

const settleRun = async() => {
  settle.loading = true
  try {
    const rate = Number(settle.model.exchangeRate) || 6.7
    localStorage.setItem(EXCHANGE_RATE_KEY, String(rate))
    // 消耗与面额不传：服务端从勾选账单的冻结值算出并随流水冻结
    await recordSettlement(settle.userId, {
      amountUsd: settle.model.amountUsd,
      exchangeRate: rate,
      note: settle.model.note,
      paidAt: settle.model.paidAt ? Number(settle.model.paidAt) : undefined,
      billIds: checkedRows.value.map(r => r.billId)
    })
    ElMessage.success(t('common.addSuccess'))
    // 结算完成：两步弹窗都关掉（确认页不关会叠在列表上）
    settleConfirm.visible = false
    settle.visible = false
    await table.getList()
  } finally {
    settle.loading = false
  }
}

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

const openPayments = (row: SupplierView) => {
  paymentsWho.value = row.username
  payments.userId = row.userId
  payments.range = [String(Math.floor(Date.now() / 1000 - 30 * day)), String(Math.floor(Date.now() / 1000))]
  payments.visible = true
  void paymentsTable.search()
}

// ── 结账明细弹窗（点击流水时间打开）：这笔结账覆盖了哪些批次账单 ────────
const detail = reactive<{ visible: boolean; row: SettlementRow | null }>({ visible: false, row: null })

// ── 名下批次弹窗（渠道管理）：按该供应商 user_id 取上号主表（总代由后端
//    按家族展开，与行的家族合计同口径）；点标识进批次明细看子表渠道 ──
const sup = reactive<{ visible: boolean; supplier: SupplierView | null }>({ visible: false, supplier: null })

const openSup = (row: SupplierView) => {
  sup.supplier = row
  sup.visible = true
}

// ── 折扣弹窗（直调）：该供应商在全部启用分组上的折扣全景 ─────────────
const rates = reactive<{ visible: boolean; user: UserRatesTarget | null }>({ visible: false, user: null })

const openRates = (row: SupplierView) => {
  rates.user = { userId: row.userId, username: row.username, nickName: row.nickName }
  rates.visible = true
}

// 结账明细的明细表、分页与口径说明都在共享组件 SettlementDetailDialog 里
const openDetail = (row: SettlementRow) => {
  detail.row = row
  detail.visible = true
}

// ── 账单渠道消耗明细弹窗：登记结账弹窗的账单日点击展开；结账明细里的
//    批次行（bill-open 事件）同样可开，userId 取该供应商 ──
const billDetail = reactive<{ visible: boolean; userId: number; bill: SettleBillRow | null }>(
  { visible: false, userId: 0, bill: null }
)

const openBillDetail = (row: SettleBillRow) => {
  billDetail.userId = settle.userId
  billDetail.bill = row
  billDetail.visible = true
}

const openDetailItem = (item: SettlementItemRow) => {
  if (!item.billId) return
  billDetail.userId = payments.userId
  billDetail.bill = {
    billId: item.billId, billDate: item.billDate || '', supplyId: item.supplyId || 0,
    label: item.name || '', type: item.type || 0, groupId: 0, group: item.group || '',
    faceUsd: item.faceUsd, rate: item.rate, payableUsd: item.payableUsd
  }
  billDetail.visible = true
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.5; }

.recon-card { margin-bottom: 16px; }

// 汇率框不占整行（el-form-item 内默认会被 input-number 撑开）
.rate-input { width: 180px; }

// 金额两行小栈（净额 + 标记）：与 settlement-log 同款，flex 子项不吃
// td 的 text-align 居中，必须自己 justify
.amt-stack {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 4px;
}

// 冲销行金额与标签
.amt-reversal { color: var(--el-color-danger); }

.rev-tag { margin-left: 6px; }

.time-link { font-weight: 500; }

// 账单行里批次 id 的灰色附注
.sub-id {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

// 按批次账单勾选结算
.items-box {
  margin-bottom: 14px;
  padding: 8px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--ga-radius-sm);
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

.settle-footer-hint { margin-right: 12px; }

// 窗口合计（footer 槽，与分页同卡片；settlement-log 同款右对齐）
.payments-total {
  padding: 2px 0;
  font-size: 13px;
  text-align: right;
}
</style>
