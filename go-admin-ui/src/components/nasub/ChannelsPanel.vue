<template>
  <div class="channels-panel">
    <!-- 统计卡（工作台同款）：渠道总数与累计消耗随当前筛选（usage，全部页
         合计——结算读这个数）；后台没有「名下结算」概念，结算卡不传不渲染 -->
    <ChannelsStats
      :count="usage?.count ?? 0"
      :used-dollar="usage?.used_dollar ?? 0"
      :stale="usage?.stale"
    />

    <!-- 批次汇总（渠道主表）：本页渠道挂的每次上号提交一行——已用 = 批次
         下全部渠道（含软删）的消耗实时汇总，已结 = 已结算批次账单的面额
         合计，待结 = 已用 − 已结；三数读时现算、不落库。点批次名称即按该
         批次过滤。渠道必挂批次，没有批次外渠道 -->
    <el-collapse v-if="supplies.length > 0" v-model="supplyOpen" class="supply-summary">
      <el-collapse-item name="open">
        <template #title>
          <span class="supply-title">{{ $t('nasub.channels.supplySummary', { count: supplies.length }) }}</span>
        </template>
        <el-table :data="supplies" size="small" class="supply-table">
          <el-table-column :label="$t('nasub.upload.label')" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">
              <el-link type="primary" :underline="false" @click="filterBySupply(row)">{{ row.label }}</el-link>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.portal.colType')" min-width="100">
            <template #default="{ row }">
              <el-tag type="info" size="small" disable-transitions>{{ typeName(row.type) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.supplyKeys')" width="80">
            <template #default="{ row }">{{ row.key_count }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.supplyChannels')" width="90">
            <template #default="{ row }">{{ row.channels }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.supplyUsed')" min-width="110">
            <template #default="{ row }">${{ Number(row.used ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.supplySettled')" min-width="110">
            <template #default="{ row }">${{ Number(row.settlement ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.supplyPending')" min-width="110">
            <template #default="{ row }">${{ Number(row.pending ?? 0).toFixed(5) }}</template>
          </el-table-column>
        </el-table>
      </el-collapse-item>
    </el-collapse>

    <!-- 筛选走 ProTable 的 search 槽（搜索面板栅格 + 自动折叠 + 窄屏抽屉）：
         关键字（批次名称/渠道名）/ 渠道类型 / 站点 / 模板 / 状态 /
         归属（后台独有）；站点与模板联动规则见 channel-filter-options -->
    <ProTable :table="table" row-key="id" selection :actions-width="240">
      <template #search>
        <el-form-item :label="$t('nasub.portal.keyword')">
          <el-input
            v-model="table.query.name"
            clearable
            :placeholder="$t('nasub.portal.keywordPh')"
            @clear="table.search()"
          />
        </el-form-item>
        <!-- 筛选下拉的数据源加载失败时给一条重试入口（此前静默为空，过滤不
             可用直到组件重挂载） -->
        <el-form-item v-if="filtersFailed" label-width="0">
          <el-button link type="danger" @click="loadFilters">{{ $t('common.refresh') }}</el-button>
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colType')">
          <el-select v-model="table.query.type" clearable :placeholder="$t('nasub.portal.filterType')" @change="table.search()">
            <el-option v-for="tp in typeOptions" :key="tp.value" :label="tp.label" :value="tp.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.pool')">
          <el-select
            v-model="table.query.poolId"
            clearable
            filterable
            :placeholder="$t('nasub.channels.allStatus')"
            @change="onPoolFilterChange"
          >
            <el-option
              v-for="p in searchPoolOptions"
              :key="p.id"
              :value="p.id"
              :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.template')">
          <el-select
            v-model="table.query.templateId"
            clearable
            filterable
            :placeholder="$t('nasub.channels.allStatus')"
            @change="table.search()"
          >
            <el-option
              v-for="tp in templateOptions"
              :key="tp.id"
              :value="tp.id"
              :label="tp.name ? `${tp.name} (#${tp.id})` : `#${tp.id}`"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colStatus')">
          <el-select v-model="table.query.status" @change="table.search()">
            <el-option :label="$t('nasub.channels.enabled')" :value="1" />
            <el-option :label="$t('nasub.channels.disabled')" :value="2" />
            <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
          </el-select>
        </el-form-item>
        <!-- 归属：供应商下拉（user_id 精确过滤；结算场景
             最常用的"选供应商看总额"不再手打名字） -->
        <el-form-item v-if="admin" :label="$t('nasub.channels.owner')">
          <el-select
            v-model="table.query.ownerId"
            clearable
            filterable
            :placeholder="$t('nasub.channels.allStatus')"
            @change="table.search()"
          >
            <el-option v-for="s in suppliers" :key="s.userId" :label="s.username" :value="s.userId" />
          </el-select>
        </el-form-item>
      </template>

      <template #toolbar>
        <!-- 上号：后台与工作台都走各自的添加供货页（/nasub/admin/upload、
             /portal/upload，按渠道分组匹配上号）；按钮随权限
             （nasub:channels:add）显隐。旧的单模板上号弹窗已下线 -->
        <el-button
          v-permisaction="['nasub:channels:add']"
          type="primary"
          @click="goUpload"
        >{{ $t('nasub.channels.addTitle') }}</el-button>
        <!-- 归属筛选路由带来的批次名等一整套复位：比内置重置多清掉路由
             keyword，所以留在工具栏而不是用 ProTable 自带的 -->
        <el-button link @click="clearFilters">{{ $t('nasub.portal.clearFilters') }}</el-button>

        <!-- 批量条：勾选后出现，批量测试（前端并发循环现有测试接口）与批量启停 -->
        <template v-if="table.selection.length > 0">
          <span class="batch-count">{{ $t('nasub.portal.selectedOf', { count: table.selection.length }) }}</span>
          <el-button
            type="primary"
            plain
            :loading="batchRunning"
            @click="runBatchTest"
          >{{ $t('nasub.portal.batchTest') }}</el-button>
          <el-button
            type="success"
            plain
            :loading="batchStatusRunning"
            @click="batchSetStatus(true)"
          >{{ $t('nasub.portal.batchEnable') }}</el-button>
          <el-button
            type="danger"
            plain
            :loading="batchStatusRunning"
            @click="batchSetStatus(false)"
          >{{ $t('nasub.portal.batchDisable') }}</el-button>
        </template>
      </template>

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
          <el-tooltip :content="row.models" :disabled="!row.models" placement="top">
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
      <!-- 生效折扣（只读）：通过的类型折扣申请 > 类型默认折扣 > 1，每日账单
           按记账时点的生效价冻结；改折扣走「折扣申请」审批流 -->
      <el-table-column v-if="admin" :label="$t('nasub.channels.rateCol')" min-width="90">
        <template #default="{ row }">{{ row.settle_rate ?? row.type_rate ?? 1 }}</template>
      </el-table-column>

      <template #actions="{ row }">
        <el-button v-if="row.push_state === 'failed'" link type="warning" @click="retryRow(row)">
          {{ $t('nasub.channels.retry') }}
        </el-button>
        <el-button link type="primary" @click="openEdit(row)">{{ $t('nasub.channels.keyAction') }}</el-button>
        <el-button link type="primary" @click="openTest(row)">{{ $t('nasub.channels.test') }}</el-button>
      </template>
      <template #empty>
        <el-empty
          :description="hasFilter ? $t('nasub.portal.emptyFiltered') : $t('nasub.portal.emptyTitle')"
        >
          <el-button v-if="!hasFilter" v-permisaction="['nasub:channels:add']" type="primary" @click="goUpload">
            {{ $t('nasub.channels.addTitle') }}
          </el-button>
          <el-button v-else link @click="clearFilters">{{ $t('nasub.portal.clearFilters') }}</el-button>
        </el-empty>
      </template>
    </ProTable>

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

    <!-- 详情弹窗：行内放不下的信息 -->
    <ChannelDetailDialog
      v-model:visible="detail.visible"
      :channel="detail.channel"
      :disable-failed="!!detail.channel && disableFailed.includes(detail.channel.id)"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import ChannelsStats from '@/components/nasub/ChannelsStats.vue'
import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import ChannelEditDialog from '@/components/nasub/ChannelEditDialog.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import ChannelDetailDialog from '@/components/nasub/ChannelDetailDialog.vue'
import {
  poolOptionsOf, templateKeptAfterPoolChange, templateOptionsOf
} from '@/components/nasub/channel-filter-options'
import { useTable } from '@/composables'
import { useVisiblePolling } from '@/composables/useVisiblePolling'
import { fmtMinute } from '@/utils/format'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listChannels, setChannelStatus, retryPlacement, testChannel,
  listChannelTypes, listPoolNames, listSuppliers,
  type ChannelItem, type ChannelTypeView, type ChannelsUsageSummary,
  type SupplyRollup, type SupplierView
} from '@/api/nasub'

/**
 * 后台渠道管理（/nasub/admin/channels，设计文档 §5.2）：与工作台
 * /portal/channels 同一套结构（统计卡 + ProTable 搜索槽筛选 + 工具栏
 * （上号/清筛选/勾选后的批量条）+ 批次汇总折叠面板 + 精简列表 + 详情
 * 弹窗），后台独有的部分保留——模板/归属筛选、结算折扣、30s 自动刷新；
 * 工作台有而这里补齐的：类型筛选、批量测试与批量启停、详情弹窗。启停
 * 先改 new-api、成功后再落库。
 */
const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const route = useRoute()
const router = useRouter()
const { t } = useI18n()

const typeName = (id: number) => channelTypeOf(id).name
const modelCount = (row: ChannelItem) => (row.models || '').split(',').filter(Boolean).length
const formatTime = (sec?: number) => (sec ? fmtMinute(sec * 1000) : '—')

const types = ref<ChannelTypeView[]>([])
const poolNames = ref<Map<number, { name: string; accept_new: boolean; enabled?: boolean }>>(new Map())
const suppliers = ref<SupplierView[]>([])

// ── The list（服务端分页；搜索：关键字/类型/站点/模板/状态/归属） ──
// 消耗汇总随每次列表回答回来（usage 挂在分页信封的同级字段上）。竞态
// 防护：只有最后一次请求能写 usage（搜索与 30s 自动刷新交叠时，过期
// 响应的汇总会压在新过滤集的表上——那数字是结算口径）。
const usage = ref<ChannelsUsageSummary | null>(null)
// 批次汇总随每次列表回答回来（supplies 挂在分页信封同级），竞态防护与
// usage 同一把序号锁：只有最后一次请求能写。
const supplies = ref<SupplyRollup[]>([])
const supplyOpen = ref<string[]>(['open'])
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
    if (seq === usageReqSeq) {
      usage.value = res.data?.usage ?? null
      supplies.value = res.data?.supplies ?? []
    }
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({
    // keyword 是上号结果卡「去渠道管理」带回来的批次名称（portal 同款口径）
    name: (route.query.keyword as string) || undefined, type: undefined, poolId: undefined,
    templateId: undefined, status: 1, ownerId: undefined
  })
})

const hasFilter = computed(() =>
  !!(table.query.name || table.query.type || table.query.poolId || table.query.templateId ||
    table.query.ownerId || table.query.status !== 1))

/** 批次汇总点批次名称 → 按该批次过滤：后端关键字按主表（nasub_supply）
 *  的批次名称命中其全部子表渠道（与结果卡「去渠道列表」同一通道）。 */
function filterBySupply(row: SupplyRollup) {
  table.query.name = row.label
  table.search()
}

// ---- 筛选选项：类型去重；站点与模板联动（channel-filter-options） ----
const typeOptions = ref<{ value: number; label: string }[]>([])

/** 搜索的站点下拉：全部站点（不限有无模板）；选了模板则只剩其所在站点。
 *  已停收（accept_new=false）的站点名后缀标记——存量渠道仍列出（accept_new
 *  语义「不收新、管存量」），筛选下拉要能区分站点现状。 */
const searchPoolOptions = computed(() =>
  poolOptionsOf([...poolNames.value.entries()].map(([id, p]) => ({
    id, name: p.accept_new === false ? `${p.name}（${t('nasub.templates.poolStopped')}）` : p.name
  })), types.value, table.query.templateId))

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
  void table.search()
}

// 定时自动刷新（30s，后台独有）：保持开关/推送/消耗新鲜；任一弹窗打开
// 或行内/批量操作进行中时跳过。页面隐藏、或页面在 keep-alive 缓存里时
// 不轮询，回来先补一拍（见 useVisiblePolling）
const AUTO_REFRESH_MS = 30000
const anyDialogOpen = () =>
  editVisible.value || [test, detail].some(d => d.visible)
useVisiblePolling(AUTO_REFRESH_MS, () => {
  if (anyDialogOpen() || toggling.value || batchRunning.value || batchStatusRunning.value) return
  void table.getList()
})

function refresh() {
  void table.getList()
}

// 筛选下拉的数据源（类型/站点/归属）：失败置 filtersFailed，搜索面板出现
// 重试入口——静默空下拉曾让过滤直到组件重挂载都不可用。
const filtersFailed = ref(false)
async function loadFilters() {
  filtersFailed.value = false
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
  filtersFailed.value = !typesRes || !poolsRes || (props.admin && !suppliersRes)
}

onMounted(loadFilters)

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

/** 启停先改 new-api、成功后再落库。远端平台对登录凭据账号的禁用拒绝 →
 *  持久警示引导联系平台。 */
async function toggleRow(row: ChannelItem, enable = row.status !== 1) {
  toggling.value = true
  try {
    await setChannelStatus(row.id, enable ? 1 : 2)
    ElMessage.success(t(enable ? 'nasub.channels.enableOk' : 'nasub.channels.disableOk'))
    if (!enable) forgetDisableFailed(row.id)
  } catch(e) {
    // 远端平台对登录凭据账号禁用/删除渠道的拒绝 → 持久警示（同工作台）
    if (/Suppliers cannot|manually disable/i.test(String((e as Error)?.message || ''))) {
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

async function retryRow(row: ChannelItem) {
  const poolId = row.placements?.[0]?.pool_id
  if (!poolId) return
  await retryPlacement(row.id, poolId)
  ElMessage.success(t('nasub.channels.retryOk'))
  await table.getList()
}

// ---- 添加供货：整页表单在添加供货页（两侧各一份入口页，共用 UploadPanel）；
//      这里只负责跳过去。单模板上号弹窗已下线 ----
function goUpload() {
  void router.push(props.admin ? '/nasub/admin/upload' : '/portal/upload')
}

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

// 详情弹窗：名称点击进入，行内放不下的信息（远端 id/优先级权重/全量模型）
const detail = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openDetail(row: ChannelItem) {
  detail.channel = row
  detail.visible = true
}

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
 * 警示计失败。已是目标态的行跳过，不空发请求。
 */
async function batchSetStatus(enable: boolean) {
  const rows = table.selection.filter(r => (enable ? r.status !== 1 : r.status !== 2))
  if (rows.length === 0) return
  batchStatusRunning.value = true
  try {
    const [ok, fail] = await runPool(rows, async row => {
      try {
        await setChannelStatus(row.id, enable ? 1 : 2)
        if (!enable) forgetDisableFailed(row.id)
        return true
      } catch(e) {
        if (!enable && /Suppliers cannot|manually disable/i.test(String((e as Error)?.message || ''))) {
          rememberDisableFailed(row.id)
          return false
        }
        throw e
      }
    })
    ElMessage({ message: t('nasub.portal.batchStatusDone', { ok, fail }), type: fail > 0 ? 'warning' : 'success', duration: 5000, showClose: true })
  } finally {
    batchStatusRunning.value = false
    await table.getList()
  }
}

// ---- 空态与筛选复位 ----
function clearFilters() {
  table.query.name = undefined
  table.query.type = undefined
  table.query.poolId = undefined
  table.query.templateId = undefined
  table.query.ownerId = undefined
  table.query.status = 1
  // keyword 来自路由查询串（上号结果卡带回）：清筛选时一并清掉，免得
  // 刷新/返回又把它带回来
  if (route.query.keyword) {
    void router.replace({ path: route.path })
  }
  void table.search()
}
</script>

<style lang="scss" scoped>
.channels-panel { width: 100%; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }

// 渠道ID列的远端 id 次行：弱化小字
.remote-id { color: var(--el-text-color-secondary); font-size: 12px; }

// 批量操作随工具栏出现（勾选后才有内容）：计数与按钮的间距对齐工具栏
.batch-count {
  margin-left: 4px;
  color: var(--el-text-color-regular);
  font-size: 13px;
}

// 批次汇总（上传主表的子表汇总）：折叠面板 + 紧凑小表，金额 5 位小数与
// 渠道列表的消耗列同口径
.supply-summary {
  margin-bottom: 12px;

  :deep(.el-collapse-item__header) { font-size: 13px; }

  :deep(.el-collapse-item__content) { padding-bottom: 10px; }
}

.supply-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-primary);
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
