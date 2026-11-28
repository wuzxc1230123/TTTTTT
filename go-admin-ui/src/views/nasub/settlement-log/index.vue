<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.users.username')">
              <el-select v-model="table.query.username" clearable filterable>
                <el-option v-for="s in suppliers" :key="s.userId" :value="s.username" :label="s.username" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.users.nickName')">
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
          <!-- 金额列 = 净额（冲销自动抵扣）；原行标"已冲销"，冲销行标"#id"；
               补记的款标"补记"并悬浮录入时间 -->
          <el-table-column :label="$t('nasub.users.amount')" min-width="150">
            <template #default="{ row }">
              <div class="amt-stack">
                <span :class="{ 'amt-reversal': row.reversesId > 0 }">
                  {{ netOf(row).toFixed(4) }}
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
          <el-table-column :label="$t('nasub.settlementLog.by')" prop="by" min-width="110" show-overflow-tooltip />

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

    <!-- 结算明细弹窗：点击流水时间打开（替代原下拉展开）。1020px：八列合计约
         890px，880px 弹窗扣掉内边距后表格会挤压/横向滚动 -->
    <el-dialog v-model="detail.visible" :title="detailTitle" width="1020px" top="8vh">
      <div v-if="detail.row">
        <el-descriptions :column="2" border size="small" class="detail-desc">
          <el-descriptions-item :label="$t('nasub.settlementLog.time')">
            {{ fmtMinute(detail.row.madeAt * 1000) }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.amount')">
            {{ netOf(detail.row).toFixed(4) }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.username')">
            {{ detail.row.username }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('nasub.users.note')">
            {{ detail.row.note || '—' }}
          </el-descriptions-item>
        </el-descriptions>
        <div v-if="detail.row.items?.length" class="items-detail">
          <el-table :data="detailPaged" size="small" border>
            <el-table-column label="#" prop="channelId" width="70" />
            <el-table-column prop="name" min-width="150" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.channels.template')" prop="template" min-width="120" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.channels.pool')" prop="pool" min-width="100" show-overflow-tooltip />
            <el-table-column :label="$t('nasub.users.face')" width="95">
              <template #default="{ row: r }">{{ r.faceUsd.toFixed(4) }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.channels.rateCol')" width="75">
              <template #default="{ row: r }">{{ r.rate }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.users.payable')" width="100">
              <template #default="{ row: r }">{{ r.payableUsd.toFixed(4) }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.settlementLog.window')" min-width="180">
              <template #default="{ row: r }">
                {{ fmtMinute(r.windowStart * 1000) }} ~ {{ fmtMinute(r.windowEnd * 1000) }}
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
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listAllSettlements, listSuppliers,
  type SettlementItemRow, type SettlementLogRow, type SupplierView
} from '@/api/nasub'

// 结账日志：所有人的结账流水（跨供应商），账号/昵称模糊 + 时间范围过滤，
// 服务端分页；数据范围（全部/仅名下）由后端 data_scope 决定。每行可展开
// 结算明细（该笔结账覆盖的渠道，面额/折扣/应付冻结）。金额列一律净额口径
// （原行扣掉已冲销部分），补记行带标记。
defineOptions({ name: 'NaSubSettlementLog' })

const { t } = useI18n()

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

// ── 结算明细弹窗（点击流水时间打开）：这笔结账覆盖了哪些渠道 ──────────
const detail = reactive<{ visible: boolean; row: SettlementLogRow | null }>({ visible: false, row: null })

// 明细渠道表前端分页：items 随流水冻结，量大时控制弹窗高度
const detailPage = ref(1)
const detailPageSize = ref(10)
const detailItems = computed<SettlementItemRow[]>(() => detail.row?.items ?? [])
const detailPaged = computed(() =>
  detailItems.value.slice((detailPage.value - 1) * detailPageSize.value, detailPage.value * detailPageSize.value)
)

const detailTitle = computed(() => {
  const row = detail.row
  const when = row ? fmtMinute(row.madeAt * 1000) : ''
  return `${t('nasub.users.itemsTitle')} · ${when}`
})

const openDetail = (row: SettlementLogRow) => {
  detail.row = row
  detailPage.value = 1
  detail.visible = true
}

// ── 账号下拉（与渠道页一致；值仍传 username，后端 LIKE 全匹配） ──
const suppliers = ref<SupplierView[]>([])
onMounted(async() => {
  try {
    const res = await listSuppliers({ pageIndex: 1, pageSize: 100 })
    suppliers.value = res.data?.list ?? []
  } catch {
    // interceptor 已提示；下拉留空退化为手输不可用（原为文本框）
  }
})
</script>

<style lang="scss" scoped>
// 结账明细回溯
.items-detail { padding: 6px 12px 10px 8px; }

.time-link { font-weight: 500; }

.detail-desc { margin-bottom: 12px; }

.detail-pager {
  justify-content: flex-end;
  margin-top: 10px;
}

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
