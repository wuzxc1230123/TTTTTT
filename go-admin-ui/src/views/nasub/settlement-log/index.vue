<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item v-if="canFilterAccount" :label="$t('nasub.users.username')">
              <el-input v-model="table.query.username" clearable />
            </el-form-item>
            <el-form-item v-if="canFilterAccount" :label="$t('nasub.users.nickName')">
              <el-input v-model="table.query.nickName" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.settlementLog.time')" class="is-wide">
              <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" @change="search" />
            </el-form-item>
          </template>

          <!-- 时间为期间口径：补记的款显示它自己的期间时间；点击时间弹窗看明细
               （这笔结账覆盖了哪些渠道：面额/折扣/应付/窗口，可回溯） -->
          <el-table-column :label="$t('nasub.settlementLog.time')" min-width="140">
            <template #default="{ row }">
              <el-link type="primary" :underline="false" class="time-link" @click="openDetail(row)">
                {{ fmtMinute(row.madeAt * 1000) }}
              </el-link>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.username')" min-width="120" show-overflow-tooltip>
            <template #default="{ row }">{{ row.username }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.nickName')" min-width="120" show-overflow-tooltip>
            <template #default="{ row }">{{ row.nickName || '—' }}</template>
          </el-table-column>
          <!-- 消耗/面额/汇率随行冻结（面额 = 面额×折扣之和；支付金额 = 面额 ÷ 汇率，
               两位小数）；列宽全部 min-width 弹性分配，避免失衡；旧数据未记则显示 — -->
          <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="105">
            <template #default="{ row }">{{ row.usedUsd > 0 ? Number(row.usedUsd).toFixed(4) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.face')" min-width="105">
            <template #default="{ row }">{{ row.settleUsd > 0 ? Number(row.settleUsd).toFixed(4) : '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.exchangeRate')" min-width="80">
            <template #default="{ row }">{{ row.exchangeRate > 0 ? row.exchangeRate : '—' }}</template>
          </el-table-column>
          <!-- 金额列 = 净额（冲销自动抵扣）；原行标"已冲销"，冲销行标"#id"；
               补记的款标"补记"并悬浮录入时间 -->
          <el-table-column :label="$t('nasub.users.payAmount')" min-width="120">
            <template #default="{ row }">
              <div class="amt-stack">
                <span :class="{ 'amt-reversal': row.reversesId > 0 }">
                  {{ netOf(row).toFixed(2) }}
                </span>
                <el-tag v-if="row.reversesId > 0" size="small" type="danger" disable-transitions class="rev-tag">
                  {{ $t('nasub.users.reversedTag') }}#{{ row.reversesId }}
                </el-tag>
                <el-tooltip v-else-if="row.reversed > 0" :content="$t('nasub.settlementLog.reversedOf', { amount: row.reversed })" placement="top">
                  <el-tag size="small" type="warning" disable-transitions class="rev-tag">
                    {{ $t('nasub.settlementLog.reversedMark') }} {{ (-row.reversed).toFixed(2) }}
                  </el-tag>
                </el-tooltip>
                <el-tooltip v-if="isBackfilled(row)" :content="$t('nasub.settlementLog.recordedAt', { time: fmtMinute(row.createdAt * 1000) })" placement="top">
                  <el-tag size="small" type="info" disable-transitions class="rev-tag">
                    {{ $t('nasub.settlementLog.backfillMark') }}
                  </el-tag>
                </el-tooltip>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.note')" prop="note" min-width="180" show-overflow-tooltip />
          <!-- 登记人（平台登记账号）只对后台显示——供应商行服务端已置空 -->
          <el-table-column v-if="!isPortal" :label="$t('nasub.settlementLog.by')" prop="by" min-width="110" show-overflow-tooltip />

          <!-- 窗口合计：当前筛选（全部行）的净结额。放 footer 槽里，跟分页同一张
               数据卡片——悬在卡片外的灰底上读起来像游离的孤行 -->
          <template #footer>
            <div v-if="table.total > 0" class="window-sum">
              {{ $t('nasub.settlementLog.windowSum') }}: <span class="sum-num">{{ sumUsd.toFixed(4) }}</span>
              <span class="form-hint">（{{ $t('nasub.settlementLog.windowSumHint') }}）</span>
            </div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 结账明细弹窗（流水行的时间点击打开）：共享组件 SettlementDetailDialog
         ——这笔结账覆盖了哪些批次账单，面额/折扣/应付都是冻结值。消耗明细
         （批次行的账单日再展开）只对后台开启：接口挂在后台 /users 前缀且
         SupplierGuard 把门，工作台角色无此授权 -->
    <SettlementDetailDialog v-model:visible="detail.visible" :payment="detail.row" :enable-bill-detail="!isPortal" @bill-open="openDetailItem" />

    <!-- 账单渠道消耗明细弹窗（后台：结账明细里批次行的账单日点击打开） -->
    <SettleBillChannelsDialog v-model:visible="billDetail.visible" :user-id="billDetail.userId" :bill="billDetail.bill" />
  </PageContainer>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import SettleBillChannelsDialog from '@/components/nasub/SettleBillChannelsDialog.vue'
import SettlementDetailDialog from '@/components/nasub/SettlementDetailDialog.vue'
import { useTable } from '@/composables'
import { useUserStore } from '@/stores/user'
import {
  listAllSettlements,
  type SettleBillRow, type SettlementItemRow, type SettlementLogRow
} from '@/api/nasub'

// 结账日志：结账流水（跨供应商），账号/昵称模糊 + 时间范围过滤，服务端
// 分页；数据范围由后端按调用者收口——管理员按 data_scope（全部/仅名下），
// 供应商为家族流水（本人+名下子供应商）。点流水时间弹结账明细（该笔结账
// 覆盖的批次账单，面额/折扣/应付冻结）。金额列一律净额口径（原行扣掉已
// 冲销部分），补记行带标记。工作台与后台共用本页（路由不同、组件同一）。
defineOptions({ name: 'NaSubSettlementLog' })

const roles = useUserStore().roles
const isPortal = roles.some(r => r.startsWith('nasub_portal'))
// 账号/昵称筛选：文本框模糊匹配；普通供应商/子供应商只见本人流水，
// 筛选无意义——不渲染。
const canFilterAccount = !isPortal || roles.includes('nasub_portal_master')

const day = 86400
const range = ref<[string, string]>([
  String(Math.floor(Date.now() / 1000 - 30 * day)),
  String(Math.floor(Date.now() / 1000))
])

/** Timestamp to the minute -- settlement times are recorded to the minute. */
const fmtMinute = (v: number | string) => {
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

const search = () => table.search()

// ── The list（服务端分页；sum 为全部筛选行的净额合计） ──────────────
const sumUsd = ref(0)
const table = useTable<SettlementLogRow, { username?: string; nickName?: string }>({
  api: async q => {
    const res = await listAllSettlements({
      username: q.username || undefined,
      nick_name: q.nickName || undefined,
      start: range.value[0], end: range.value[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    sumUsd.value = Number(res.data?.sumUsd ?? 0)
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ username: undefined, nickName: undefined })
})

// 净额 = 金额 − 已冲销合计；补记 = 期间时间 ≠ 录入时间
const netOf = (row: SettlementLogRow) => Number(row.amountUsd || 0) - Number(row.reversed || 0)
const isBackfilled = (row: SettlementLogRow) =>
  Number(row.paidAt || 0) > 0 && Math.abs(Number(row.madeAt) - Number(row.createdAt)) >= 60

// ── 结账明细弹窗（点击流水时间打开）：明细表与口径说明在共享组件里 ──────
const detail = reactive<{ visible: boolean; row: SettlementLogRow | null }>({ visible: false, row: null })

const openDetail = (row: SettlementLogRow) => {
  detail.row = row
  detail.visible = true
}

// ── 账单渠道消耗明细（仅后台；enable-bill-detail 随角色关闭，工作台不会
//    触发 bill-open）：明细行冻结值直接展开，userId 取该笔流水的账号 ──
const billDetail = reactive<{ visible: boolean; userId: number; bill: SettleBillRow | null }>(
  { visible: false, userId: 0, bill: null }
)

const openDetailItem = (item: SettlementItemRow) => {
  if (!item.billId) return
  billDetail.userId = detail.row?.userId ?? 0
  billDetail.bill = {
    billId: item.billId, billDate: item.billDate || '', supplyId: item.supplyId || 0,
    label: item.name || '', type: item.type || 0, groupId: 0, group: item.group || '',
    faceUsd: item.faceUsd, rate: item.rate, payableUsd: item.payableUsd
  }
  billDetail.visible = true
}
</script>

<style lang="scss" scoped>
.time-link { font-weight: 500; }

// 金额两行小栈（净额 + 标记）与窗口合计条
.amt-stack {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.window-sum {
  margin-top: 8px;
  text-align: right;
  font-size: 13px;
}

.sum-num {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
</style>
