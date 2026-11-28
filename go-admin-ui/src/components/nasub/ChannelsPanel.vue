<template>
  <div class="channels-panel">
    <!-- 统计卡（工作台同款）：渠道总数与累计消耗随当前筛选（usage，全部页
         合计——结算读这个数）；后台没有「名下结算」概念，结算卡不传不渲染 -->
    <ChannelsStats
      :count="usage?.count ?? 0"
      :used-dollar="usage?.used_dollar ?? 0"
      :stale="usage?.stale"
    />

    <div class="list-head">
      <h2 class="list-title">{{ $t('nasub.channels.panelTitle') }}</h2>
      <div class="list-actions">
        <!-- 上号：后台与工作台都开放，按钮随权限（nasub:channels:add）显隐 -->
        <el-button
          v-permisaction="['nasub:channels:add']"
          type="primary"
          @click="openCreate"
        >{{ $t('nasub.channels.addTitle') }}</el-button>
        <el-button :loading="table.loading" @click="refresh">
          {{ $t('nasub.portal.refresh') }}
        </el-button>
      </div>
    </div>

    <!-- 筛选（工作台同款横排）：关键字（推送名/标签）/ 渠道类型 / 站点 /
         模板 / 状态 / 归属（后台独有）；站点与模板联动规则见
         channel-filter-options -->
    <div class="filter-row">
      <el-input
        v-model="table.query.name"
        clearable
        :placeholder="$t('nasub.portal.keywordPh')"
        class="filter-keyword"
        @keyup.enter="table.search()"
      />
      <el-select v-model="table.query.type" clearable :placeholder="$t('nasub.portal.filterType')" class="filter-select">
        <el-option v-for="tp in typeOptions" :key="tp.value" :label="tp.label" :value="tp.value" />
      </el-select>
      <el-select
        v-model="table.query.poolId"
        clearable
        filterable
        :placeholder="$t('nasub.channels.pool')"
        class="filter-select"
        @change="onPoolFilterChange"
      >
        <el-option
          v-for="p in searchPoolOptions"
          :key="p.id"
          :value="p.id"
          :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`"
        />
      </el-select>
      <el-select
        v-model="table.query.templateId"
        clearable
        filterable
        :placeholder="$t('nasub.channels.template')"
        class="filter-select"
      >
        <el-option
          v-for="tp in templateOptions"
          :key="tp.id"
          :value="tp.id"
          :label="tp.name ? `${tp.name} (#${tp.id})` : `#${tp.id}`"
        />
      </el-select>
      <el-select v-model="table.query.status" class="filter-select">
        <el-option :label="$t('nasub.channels.enabled')" :value="1" />
        <el-option :label="$t('nasub.channels.disabled')" :value="2" />
        <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
      </el-select>
      <!-- 归属：供应商下拉（user_id 精确过滤；结算场景
           最常用的"选供应商看总额"不再手打名字） -->
      <el-select
        v-model="table.query.ownerId"
        clearable
        filterable
        :placeholder="$t('nasub.channels.owner')"
        class="filter-select"
      >
        <el-option v-for="s in suppliers" :key="s.userId" :label="s.username" :value="s.userId" />
      </el-select>
      <el-button link @click="clearFilters">{{ $t('nasub.portal.clearFilters') }}</el-button>
    </div>

    <!-- 批量条：勾选后出现，批量测试（前端并发循环现有测试接口）与批量启停 -->
    <div v-if="table.selection.length > 0" class="batch-bar">
      <span class="batch-count">{{ $t('nasub.portal.selectedOf', { count: table.selection.length }) }}</span>
      <el-button
        size="small"
        type="primary"
        :loading="batchRunning"
        @click="runBatchTest"
      >{{ $t('nasub.portal.batchTest') }}</el-button>
      <el-button
        size="small"
        type="success"
        :loading="batchStatusRunning"
        @click="batchSetStatus(true)"
      >{{ $t('nasub.portal.batchEnable') }}</el-button>
      <el-button
        size="small"
        type="danger"
        :loading="batchStatusRunning"
        @click="batchSetStatus(false)"
      >{{ $t('nasub.portal.batchDisable') }}</el-button>
    </div>

    <ProTable :table="table" row-key="id" selection :actions-width="280">
      <!-- 渠道ID：本地 id 主显（系统内沟通/筛选都用它），远端 new-api 的
           id 次行小字——在远端平台操作时才需要它 -->
      <el-table-column :label="$t('nasub.channels.channelId')" min-width="110">
        <template #default="{ row }">
          <div>{{ row.id }}</div>
          <div v-if="row.newapi_channel_id" class="remote-id">
            {{ $t('nasub.channels.remoteId') }} {{ row.newapi_channel_id }}
          </div>
        </template>
      </el-table-column>
      <!-- 名称：点击开详情弹窗（行内放不下的信息收进弹窗），标签次行 -->
      <el-table-column :label="$t('nasub.channels.name')" min-width="220" show-overflow-tooltip>
        <template #default="{ row }">
          <el-link type="primary" :underline="false" class="name-link" @click="openDetail(row)">
            {{ row.name }}
          </el-link>
          <div v-if="row.label" class="label-line">{{ row.label }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colType')" min-width="100">
        <template #default="{ row }">
          <el-tag type="info" size="small" disable-transitions>{{ typeName(row.type) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.pool')" min-width="110">
        <template #default="{ row }">{{ row.pool_name || (row.pool_id ? '#' + row.pool_id : '—') }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.template')" min-width="130" show-overflow-tooltip>
        <template #default="{ row }">{{ row.template_name || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colModels')" min-width="90">
        <template #default="{ row }">
          <el-tooltip :content="row.models" placement="top">
            <span>{{ $t('nasub.portal.modelCount', { count: modelCount(row) }) }}</span>
          </el-tooltip>
        </template>
      </el-table-column>
      <!-- 复合状态列（后台/工作台同源）：开关表达启停，推送/平台管控/
           禁用失败以叠加标签说清——替代旧版状态、推送两处分散的信息通道 -->
      <el-table-column :label="$t('nasub.portal.colStatus')" min-width="170">
        <template #default="{ row }">
          <ChannelStatusCell
            :row="row"
            :with-switch="admin"
            :switch-disabled="toggling"
            :disable-failed="disableFailed.includes(row.id)"
            @toggle="enable => toggleRow(row, enable)"
          />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="100">
        <!-- 5 位小数（与结算页金额口径一致）：单渠道消耗常在分以下，2 位会把 $0.0006 显示成 $0.00 -->
        <template #default="{ row }">${{ Number(row.used_dollar ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.createdAt')" min-width="150">
        <template #default="{ row }">
          <span v-if="row.created_time">{{ formatTime(row.created_time) }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column v-if="admin" :label="$t('nasub.channels.owner')" min-width="130">
        <template #default="{ row }">
          <span v-if="row.owner">{{ row.owner.username || row.owner.admin_username }}</span>
        </template>
      </el-table-column>
      <!-- 折扣（后台）：本渠道覆盖价加粗标「渠道」，否则显示随模板的基准价 -->
      <el-table-column v-if="admin" :label="$t('nasub.channels.rateCol')" min-width="110">
        <template #default="{ row }">
          <template v-if="row.settle_rate != null">
            <span class="rate-own">{{ row.settle_rate }}</span>
            <el-tag size="small" type="warning" disable-transitions class="rate-tag">
              {{ $t('nasub.channels.rateOwn') }}
            </el-tag>
          </template>
          <span v-else class="rate-inherit">{{ row.template_rate ?? 1 }}</span>
        </template>
      </el-table-column>

      <template #actions="{ row }">
        <el-button v-if="row.push_state === 'failed'" link type="warning" @click="retryRow(row)">
          {{ $t('nasub.channels.retry') }}
        </el-button>
        <el-button v-if="admin" link type="primary" @click="openRate(row)">
          {{ $t('nasub.channels.rateAction') }}
        </el-button>
        <el-button link type="primary" @click="openEdit(row)">{{ $t('nasub.channels.keyAction') }}</el-button>
        <el-button link type="primary" @click="openTest(row)">{{ $t('nasub.channels.test') }}</el-button>
        <!-- 未推送上站点的渠道远端还没有日志，账单无从读起 -->
        <el-button
          v-if="row.newapi_channel_id > 0"
          link
          type="primary"
          @click="openBill(row)"
        >{{ $t('nasub.portal.bill') }}</el-button>
      </template>
      <template #empty>
        <el-empty
          :description="hasFilter ? $t('nasub.portal.emptyFiltered') : $t('nasub.portal.emptyTitle')"
        >
          <el-button v-if="!hasFilter" v-permisaction="['nasub:channels:add']" type="primary" @click="openCreate">
            {{ $t('nasub.channels.addTitle') }}
          </el-button>
          <el-button v-else link @click="clearFilters">{{ $t('nasub.portal.clearFilters') }}</el-button>
        </el-empty>
      </template>
    </ProTable>

    <!-- 添加供货弹窗：公共组件（/portal/channels 与后台渠道管理共用），
         逻辑与 /portal/upload 同一套，Tab 分区对齐渠道模板表单 -->
    <AddSupplyDialog v-model:visible="form.visible" :admin="props.admin" @saved="refresh" />

    <!-- 结算折扣（每人每渠道各自定价）：覆盖模板价或清除回随模板 -->
    <el-dialog v-model="rate.visible" :title="$t('nasub.channels.rateTitle')" width="440px" :close-on-click-modal="false">
      <div class="form-hint rate-context">
        {{ rate.channelName }} · {{ $t('nasub.channels.rateTemplateBase') }} {{ rate.templateRate }}
      </div>
      <el-form label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.channels.rateCol')">
          <el-input-number
            v-model="rate.model"
            :min="0"
            :max="1000"
            :precision="4"
            :step="0.1"
            :placeholder="String(rate.templateRate)"
          />
          <el-button link type="warning" @click="rate.model = undefined">{{ $t('nasub.channels.rateClear') }}</el-button>
          <div class="form-hint">{{ $t('nasub.channels.rateHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="rate.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="rate.loading" @click="rateRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 修改渠道：共享弹窗（ChannelEditDialog，工作台与后台同源）——
         密钥/类型附加配置/模型范围可改，管理员另带高级基线覆盖 -->
    <ChannelEditDialog
      ref="editRef"
      v-model:visible="editVisible"
      :admin="props.admin"
      @saved="refresh"
    />

    <!-- 渠道测试：选模型，跑 new-api 的测试并展示结果（弹窗内完成） -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />

    <!-- 实时账单（单渠道弹窗）：后台行操作直达，渠道/站点随行带入 -->
    <ChannelBillDialog v-model:visible="bill.visible" :channel="bill.channel" />

    <!-- proof 弹窗（上号/启停/折扣前）：会话窗口内复用，见 composables/useProof -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />

    <!-- 详情弹窗：行内放不下的信息 -->
    <ChannelDetailDialog
      v-model:visible="detail.visible"
      :channel="detail.channel"
      :disable-failed="!!detail.channel && disableFailed.includes(detail.channel.id)"
      @test="detail.channel && openTest(detail.channel)"
      @edit="detail.channel && openEdit(detail.channel)"
      @toggle="detail.channel && toggleRow(detail.channel)"
      @retry="detail.channel && retryRow(detail.channel)"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import ChannelsStats from '@/components/nasub/ChannelsStats.vue'
import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import ChannelEditDialog from '@/components/nasub/ChannelEditDialog.vue'
import AddSupplyDialog from '@/components/nasub/AddSupplyDialog.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import ChannelBillDialog from '@/components/nasub/ChannelBillDialog.vue'
import ChannelDetailDialog from '@/components/nasub/ChannelDetailDialog.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import {
  poolOptionsOf, templateKeptAfterPoolChange, templateOptionsOf
} from '@/components/nasub/channel-filter-options'
import { useTable } from '@/composables'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listChannels, setChannelStatus, setChannelRate, retryPlacement, testChannel,
  listChannelTypes, listPoolNames, listSuppliers,
  type ChannelItem, type ChannelTypeView, type ChannelsUsageSummary, type SupplierView
} from '@/api/nasub'

/**
 * 后台渠道管理（/nasub/admin/channels，设计文档 §5.2）：与工作台
 * /portal/channels 同一套结构（统计卡 + 横排筛选 + 批量条 + 精简列表 +
 * 详情弹窗），后台独有的部分保留——配置详情展开行、模板/归属筛选、
 * 结算折扣、30s 自动刷新；工作台有而这里补齐的：类型筛选、批量测试
 * 与批量启停、手动刷新、详情弹窗、单渠道实时账单。启停与折扣是敏感
 * 操作，先过 proof（channel.save）；启停先改 new-api、成功后再落库。
 */
const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const { t } = useI18n()

const typeName = (id: number) => channelTypeOf(id).name
const modelCount = (row: ChannelItem) => (row.models || '').split(',').filter(Boolean).length
const formatTime = (sec?: number) => (sec ? new Date(sec * 1000).toLocaleString() : '—')

const types = ref<ChannelTypeView[]>([])
const poolNames = ref<Map<number, { name: string; accept_new: boolean; enabled?: boolean }>>(new Map())
const suppliers = ref<SupplierView[]>([])

// ── The list（服务端分页；搜索：关键字/类型/站点/模板/状态/归属） ──
// 消耗汇总随每次列表回答回来（usage 挂在分页信封的同级字段上）。竞态
// 防护：只有最后一次请求能写 usage（搜索与 30s 自动刷新交叠时，过期
// 响应的汇总会压在新过滤集的表上——那数字是结算口径）。
const usage = ref<ChannelsUsageSummary | null>(null)
let usageReqSeq = 0
const table = useTable<ChannelItem, {
  name?: string; type?: number; poolId?: number; templateId?: number; status?: number; ownerId?: number
}>({
  api: async q => {
    const seq = ++usageReqSeq
    const res = await listChannels({
      name: q.name, type: q.type, pool_id: q.poolId, template_id: q.templateId || undefined,
      status: q.status, user_id: q.ownerId || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    if (seq === usageReqSeq) usage.value = res.data?.usage ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({
    name: undefined, type: undefined, poolId: undefined, templateId: undefined,
    status: 1, ownerId: undefined
  })
})

const hasFilter = computed(() =>
  !!(table.query.name || table.query.type || table.query.poolId || table.query.templateId ||
    table.query.ownerId || table.query.status !== 1))

// ---- 筛选选项：类型去重；站点与模板联动（channel-filter-options） ----
const typeOptions = ref<{ value: number; label: string }[]>([])

/** 搜索的站点下拉：全部站点（不限有无模板）；选了模板则只剩其所在站点。 */
const searchPoolOptions = computed(() =>
  poolOptionsOf([...poolNames.value.entries()].map(([id, p]) => ({ id, name: p.name })), types.value, table.query.templateId))

/** 搜索的模板下拉：启用模板去重，选了站点只显示该站点的模板
 *  （与上号表单同一步调）。 */
const templateOptions = computed(() =>
  templateOptionsOf(types.value, table.query.poolId))

/** 站点与模板联动：换站点后已选模板不属于它就清掉，让随后的搜索只用
 *  站点条件；清空站点不动模板（模板单独筛选仍有效）。 */
const onPoolFilterChange = () => {
  if (!templateKeptAfterPoolChange(types.value, table.query.templateId, table.query.poolId)) {
    table.query.templateId = undefined
  }
}

// 定时自动刷新（30s，后台独有）：保持开关/推送/消耗新鲜；任一弹窗打开
// 或行内/批量操作进行中时跳过
const AUTO_REFRESH_MS = 30000
let autoTimer: number | undefined
const anyDialogOpen = () =>
  editVisible.value || [form, proof, rate, test, bill, detail].some(d => d.visible)
onMounted(() => {
  autoTimer = window.setInterval(() => {
    if (anyDialogOpen() || toggling.value || batchRunning.value || batchStatusRunning.value) return
    void table.getList()
  }, AUTO_REFRESH_MS)
})
onBeforeUnmount(() => {
  if (autoTimer !== undefined) window.clearInterval(autoTimer)
})

function refresh() {
  void table.getList()
}

onMounted(async() => {
  const asks: Promise<unknown>[] = [listChannelTypes(), listPoolNames()]
  // 归属下拉（后台侧）：一页拉足，供应商数量远超百个再分页也不迟
  if (props.admin) asks.push(listSuppliers({ pageIndex: 1, pageSize: 100 }))
  const [typesRes, poolsRes, suppliersRes] = await Promise.all(asks.map(p => p.catch(() => null)))
  if (typesRes) {
    types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
    const seen = new Map<number, string>()
    for (const tp of types.value) if (!seen.has(tp.type)) seen.set(tp.type, typeName(tp.type))
    typeOptions.value = [...seen.entries()].map(([value, label]) => ({ value, label }))
  }
  if (poolsRes) {
    poolNames.value = new Map(
      (((poolsRes as unknown as { data: { id: number; name: string; accept_new: boolean; enabled?: boolean }[] }).data) ?? [])
        .map(p => [p.id, { name: p.name, accept_new: p.accept_new, enabled: p.enabled }] as const)
    )
  }
  if (suppliersRes) {
    suppliers.value = (suppliersRes as unknown as { data: { list?: SupplierView[] }}).data?.list ?? []
  }
})

// ---- 禁用失败（远端平台管控拒绝）的持久警示：跨刷新记录，直到禁用成功
//      或渠道消失（后台与工作台同一份 localStorage 键） ────────────────
const LS_DISABLE_FAILED = 'nasub-disable-failed'
const loadDisableFailed = (): number[] => {
  try {
    const v = JSON.parse(localStorage.getItem(LS_DISABLE_FAILED) || '[]')
    return Array.isArray(v) ? v : []
  } catch {
    return [] // 键值损坏不应挂掉整个面板
  }
}
const disableFailed = ref<number[]>(loadDisableFailed())
const rememberDisableFailed = (id: number) => {
  if (!disableFailed.value.includes(id)) disableFailed.value = [...disableFailed.value, id]
  localStorage.setItem(LS_DISABLE_FAILED, JSON.stringify(disableFailed.value))
}
const forgetDisableFailed = (id: number) => {
  disableFailed.value = disableFailed.value.filter(x => x !== id)
  localStorage.setItem(LS_DISABLE_FAILED, JSON.stringify(disableFailed.value))
}

// ---- 行操作：启停（开关 / 详情弹窗，缺省取「当前非启用即启用」） ----
const toggling = ref(false)

/** 启停先改 new-api、成功后再落库；会话过期被拒时回退补验。远端平台对
 *  登录凭据账号的禁用拒绝 → 持久警示引导联系平台。 */
function toggleRow(row: ChannelItem, enable = row.status !== 1) {
  const run = async(token: string) => {
    toggling.value = true
    try {
      await setChannelStatus(row.id, enable ? 1 : 2, token)
      ElMessage.success(t(enable ? 'nasub.channels.enableOk' : 'nasub.channels.disableOk'))
      if (!enable) forgetDisableFailed(row.id)
    } catch(e) {
      const msg = String((e as Error)?.message || '')
      if (msg.includes(PROOF_REJECTED)) {
        withProof(retryToken => void run(retryToken))
        return
      }
      // 远端平台对登录凭据账号禁用/删除渠道的拒绝 → 持久警示（同工作台）
      if (/Suppliers cannot|manually disable/i.test(msg)) {
        rememberDisableFailed(row.id)
        ElMessage({ message: t('nasub.channels.platformManagedBlock'), type: 'warning', duration: 6000, showClose: true })
        return
      }
      throw e
    } finally {
      toggling.value = false
      await table.getList() // 失败/取消都回读，开关不留在错位状态
    }
  }
  void run('')
}

async function retryRow(row: ChannelItem) {
  const poolId = row.placements?.[0]?.pool_id
  if (!poolId) return
  await retryPlacement(row.id, poolId)
  ElMessage.success(t('nasub.channels.retryOk'))
  await table.getList()
}

// ---- 添加供货：显隐在组件外（AddSupplyDialog 承载全部表单逻辑） ----
const form = reactive({ visible: false })

const openCreate = () => { form.visible = true }

// ---- 结算折扣（每人每渠道各自定价；清空 = 随模板） ─────────────────
const rate = reactive({
  visible: false, loading: false, channelId: 0, channelName: '', templateRate: 1,
  model: undefined as number | undefined
})

const openRate = (row: ChannelItem) => {
  rate.channelId = row.id
  rate.channelName = row.name || row.label
  rate.templateRate = row.template_rate ?? 1
  rate.model = row.settle_rate ?? undefined
  rate.visible = true
}

const rateRun = () => withProof(async token => {
  rate.loading = true
  try {
    await setChannelRate(rate.channelId, rate.model ?? null, token)
    ElMessage.success(t('nasub.channels.rateOk'))
    rate.visible = false
    await table.getList()
  } finally {
    rate.loading = false
  }
})

// ---- 修改渠道：共享弹窗 ChannelEditDialog（工作台与后台同源） ──────
const editVisible = ref(false)
const editRef = ref<{ open: (row: ChannelItem) => void } | null>(null)

const openEdit = (row: ChannelItem) => {
  editRef.value?.open(row)
}

// 渠道测试：行内弹窗（设计 §5.2 的共享面板）
const test = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openTest(row: ChannelItem) {
  test.channel = row
  test.visible = true
}

// 实时账单：单渠道弹窗（与工作台同款，后台直达）
const bill = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openBill(row: ChannelItem) {
  bill.channel = row
  bill.visible = true
}

// 详情弹窗：名称点击进入，行内放不下的信息（远端 id/优先级权重/全量模型）
const detail = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openDetail(row: ChannelItem) {
  detail.channel = row
  detail.visible = true
}

// ---- proof（channel.save）：启停/折扣前二验，会话窗口内复用 ----
const { withProof, proof, proofRun } = useProof('channel.save')

// ---- 批量操作：勾选渠道并发 5 逐个调用，汇总成功/失败数 ───────────
const batchRunning = ref(false)
const batchStatusRunning = ref(false)

/** 并发池（批量测试/批量启停共用）：fn 返回是否成功，返回 [成功数, 失败数]。 */
async function runPool<T>(items: T[], fn: (item: T) => Promise<boolean>): Promise<[number, number]> {
  let ok = 0
  let fail = 0
  let cursor = 0
  const CONCURRENCY = 5
  async function worker() {
    while (cursor < items.length) {
      const item = items[cursor++]
      try {
        if (await fn(item)) ok++
        else fail++
      } catch {
        fail++
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(CONCURRENCY, items.length) }, worker))
  return [ok, fail]
}

async function runBatchTest() {
  const rows = table.selection.filter(r => r.newapi_channel_id > 0)
  if (rows.length === 0) return
  batchRunning.value = true
  try {
    const [ok, fail] = await runPool(rows, async row => {
      const res = await testChannel(row.id)
      const data = (res.data ?? {}) as { success?: boolean }
      return !!data.success
    })
    ElMessage({ message: t('nasub.portal.batchDone', { ok, fail }), type: fail > 0 ? 'warning' : 'success', duration: 5000, showClose: true })
  } finally {
    batchRunning.value = false
    await table.getList()
  }
}

/**
 * 批量启停：与状态列开关同一接口与口径——平台管控远端拒绝禁用记持久
 * 警示计失败；proof 被拒整批回退补验重跑。已是目标态的行跳过，不空发
 * 请求。
 */
function batchSetStatus(enable: boolean) {
  const rows = table.selection.filter(r => (enable ? r.status !== 1 : r.status !== 2))
  if (rows.length === 0) return
  const run = async(token: string) => {
    batchStatusRunning.value = true
    let needProof = false
    try {
      const [ok, fail] = await runPool(rows, async row => {
        try {
          await setChannelStatus(row.id, enable ? 1 : 2, token)
          if (!enable) forgetDisableFailed(row.id)
          return true
        } catch(e) {
          const msg = String((e as Error)?.message || '')
          if (msg.includes(PROOF_REJECTED)) {
            needProof = true
            return false
          }
          if (!enable && /Suppliers cannot|manually disable/i.test(msg)) {
            rememberDisableFailed(row.id)
            return false
          }
          throw e
        }
      })
      if (needProof) {
        withProof(retryToken => void run(retryToken))
        return
      }
      ElMessage({ message: t('nasub.portal.batchStatusDone', { ok, fail }), type: fail > 0 ? 'warning' : 'success', duration: 5000, showClose: true })
    } finally {
      batchStatusRunning.value = false
      await table.getList()
    }
  }
  void run('')
}

// ---- 空态与筛选复位 ----
function clearFilters() {
  table.query.name = undefined
  table.query.type = undefined
  table.query.poolId = undefined
  table.query.templateId = undefined
  table.query.ownerId = undefined
  table.query.status = 1
}
</script>

<style lang="scss" scoped>
.channels-panel { width: 100%; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }

// 渠道ID列的远端 id 次行：弱化小字
.remote-id { color: var(--el-text-color-secondary); font-size: 12px; }

// 折扣列：覆盖价醒目、继承价弱化
.rate-own { font-weight: 600; color: var(--el-color-warning); }

.rate-tag { margin-left: 4px; }

.rate-inherit { color: var(--el-text-color-secondary); }

.rate-context { margin-bottom: 12px; }

.list-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.list-title {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.list-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.filter-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.filter-keyword { width: 240px; }

.filter-select { width: 150px; }

.batch-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  margin-bottom: 10px;
  background: var(--el-color-primary-light-9);
  border-radius: 4px;
}

.batch-count {
  color: var(--el-text-color-regular);
  font-size: 13px;
}

.name-link {
  font-weight: 500;
}

.label-line {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.muted { color: var(--el-text-color-secondary); }
</style>
