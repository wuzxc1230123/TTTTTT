<template>
  <!-- 第一步：登记结账 — 该供应商家族全部未结算的批次账单（上传批次 × 账单日：
       账单日期/批次/渠道分类/渠道分组/面额/折扣/结算金额），多选要结的账单。
       结算金额 = 出账时冻结的面额 × 折扣，与列表待结同口径。1000px：七列合计
       约 800px，窄了会横向滚动把勾选框挤出可视区 -->
  <el-dialog v-model="visible" :title="$t('nasub.users.settle')" width="960px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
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
      <el-button @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
      <el-button
        type="primary"
        :disabled="checkedRows.length === 0"
        @click="step2.visible = true"
      >{{ $t('nasub.users.settleSelected') }}</el-button>
    </template>
  </el-dialog>

  <!-- 第二步：结算确认（汇率、支付金额与登记提交都在子弹窗）。key 取开窗
       轮次：每轮登记重挂一次，备注与期间时间从零开始；同一轮里返回第一步
       改勾选再进来，已填的还在 -->
  <SupplierSettleConfirmDialog
    :key="round"
    v-model:visible="step2.visible"
    :user-id="supplier?.userId ?? 0"
    :level="supplier?.level ?? 1"
    :bills="checkedRows"
    @done="onSettled"
  />

  <!-- 账单渠道消耗明细弹窗（账单日点击打开） -->
  <SettleBillChannelsDialog v-model:visible="billDetail.visible" :user-id="supplier?.userId ?? 0" :bill="billDetail.bill" />
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'

import Pagination from '@/components/Pagination/index.vue'
import SettleBillChannelsDialog from '@/components/nasub/SettleBillChannelsDialog.vue'
import SupplierSettleConfirmDialog from '@/components/nasub/SupplierSettleConfirmDialog.vue'
import { formatRate } from '@/utils/format'
import { CHANNEL_TYPE_CATALOG, channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listSettleItems, listChannelGroups,
  type SettleBillRow, type SettleBillsResp, type ChannelGroupItem, type SupplierView
} from '@/api/nasub'

/**
 * 「登记结账」弹窗（供应商管理页）。本组件是第一步：勾选该供应商家族未结算
 * 的批次账单（上传批次 × 账单日：筛选 + 服务端分页，勾选跨页保留），应付 =
 * 出账时冻结的面额 × 折扣，与列表待结同口径；第二步（汇率、支付金额、登记
 * 提交）在 SupplierSettleConfirmDialog。账单日可点开逐渠道消耗明细（本弹窗
 * 自持）。登记成功对外发 settled，页面据此刷新列表。
 */
const props = defineProps<{ supplier: SupplierView | null }>()
const emit = defineEmits<{ settled: [] }>()

const visible = defineModel<boolean>('visible')

// ── 第一步：勾选批次账单（应付 = 出账时冻结的面额 × 折扣） ────────────
const settleItems = ref<SettleBillsResp | null>(null)
const itemsTable = ref()
const checkedRows = ref<SettleBillRow[]>([])
// 弹窗账单表：过滤 + 服务端分页；勾选跨页保留（reserve-selection）
const itemRows = computed(() => settleItems.value?.bills ?? [])
const itemQuery = reactive({
  label: '', type: undefined as number | undefined, groupId: undefined as number | undefined,
  page: 1, pageSize: 10
})
const checkedRemaining = computed(() =>
  checkedRows.value.reduce((s, r) => s + Number(r.payableUsd || 0), 0))
const onItemsSel = (rows: SettleBillRow[]) => { checkedRows.value = rows }
/** 清空勾选：el-dialog 不销毁内容 + reserve-selection 会把上一轮勾选留到
 *  下次打开/过滤之后，计数与可见行对不上；每次打开、每次改过滤都从干净
 *  状态开始（翻页保留勾选不受影响，那是用户自己的选择）。 */
const clearItemsSelection = async() => {
  await nextTick()
  checkedRows.value = []
  itemsTable.value?.clearSelection()
}

// 最近一次拉页的序号：迟到的旧响应不落地——连续改筛选时慢的那次后到，
// 照单全收会让表格显示与筛选条对不上的一页（与 useTable 同一护栏）
let loadToken = 0
/** 拉一页未结算账单。失败清空而不是留着上一筛选的行（筛选条已经描述了
 *  另一次查询）；拦截器已提示，这里不叠、也不向外抛。 */
const loadItems = async() => {
  if (!props.supplier) return
  const token = ++loadToken
  try {
    const res = await listSettleItems(props.supplier.userId, {
      label: itemQuery.label.trim() || undefined,
      type: itemQuery.type || undefined,
      group_id: itemQuery.groupId || undefined,
      pageIndex: itemQuery.page, pageSize: itemQuery.pageSize
    })
    if (token !== loadToken) return
    settleItems.value = res.data ?? null
  } catch {
    if (token !== loadToken) return
    settleItems.value = null
  }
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
// 过滤下拉数据：渠道分类（类型目录）+ 渠道分组（接口失败静默退化为空）
const typeOptions = CHANNEL_TYPE_CATALOG.map(ct => ({ value: ct.id, label: ct.name }))
const groupFilter = ref<ChannelGroupItem[]>([])

onMounted(async() => {
  try {
    const res = await listChannelGroups()
    groupFilter.value = res.data ?? []
  } catch {
    // interceptor 已提示；过滤下拉留空
  }
})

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

// ── 第二步：结算确认在子弹窗；它登记成功回 done，本弹窗随之关掉并把事情
//    告诉页面 ────────────────────────────────────────────────────────
const step2 = reactive({ visible: false })
// 开窗轮次：第二步的 key，每轮登记重挂一次
const round = ref(0)

const onSettled = () => {
  visible.value = false
  emit('settled')
}

// ── 账单渠道消耗明细弹窗：账单日点击展开，userId 取该供应商 ──────────
const billDetail = reactive<{ visible: boolean; bill: SettleBillRow | null }>(
  { visible: false, bill: null }
)

const openBillDetail = (row: SettleBillRow) => {
  billDetail.bill = row
  billDetail.visible = true
}

// 打开（页面置 visible = true）：过滤回初始、清空勾选、第二步换新一轮、拉
// 第一页。放在全部状态之后：immediate 让「挂载时已打开」也走同一条路。
watch(visible, async v => {
  if (!v) return
  step2.visible = false
  round.value++
  settleItems.value = null
  checkedRows.value = []
  itemQuery.label = ''
  itemQuery.type = undefined
  itemQuery.groupId = undefined
  itemQuery.page = 1
  // 账单表（第一页）：该供应商家族的全部未结算批次账单。
  // 打开即清空全部勾选：内容不随弹窗销毁且 reserve-selection 会留下上一
  // 轮的选择，旧的"默认全选"在重开时会把它反选掉（全选状态来回翻转）。
  await loadItems()
  await clearItemsSelection()
}, { immediate: true })
</script>

<style lang="scss" scoped>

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

.settle-footer-hint { margin-right: 12px; }
</style>
