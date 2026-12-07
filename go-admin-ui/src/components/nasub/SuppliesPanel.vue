<template>
  <div class="supplies-panel">
    <!-- 失联渠道页专属：最近一次全量复刻清点出的站点孤儿——远端有、本地
         无归属（推送与落库之间进程中断留下的无主渠道），明细在台账 JSON
         列，这里点名供管理员去站点上人工处置。 -->
    <el-alert
      v-if="lostOnly && orphans.length"
      type="warning"
      :closable="false"
      class="resync-orphans"
    >
      <template #title>
        {{ t('nasub.lost.resyncOrphans', { n: orphans.length }) }}
      </template>
      <div v-for="o in orphans" :key="`${o.pool_id}-${o.id}`" class="orphan-line">
        #{{ o.id }} {{ o.name }}（{{ t('nasub.channels.pool') }} {{ o.pool_id }}）
      </div>
    </el-alert>
    <!-- 主表视图：一次提交一行，批次名称列 = 主表自己的名字（子表渠道
         明细在弹窗里，渠道按「标识-日期-时间-随机码」各自命名）；
         金额三列 = 名下渠道（含软删）的汇总。筛选/工具栏与站点管理页同款
         （ProTable 的 search/toolbar 槽）。 -->
    <ProTable :table="table">
      <template #search>
        <el-form-item :label="$t('nasub.supplies.batchName')">
          <el-input
            v-model="table.query.label"
            clearable
            :placeholder="$t('nasub.supplies.labelPh')"
            @keyup.enter="table.search()"
            @clear="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colType')">
          <el-select v-model="table.query.type" clearable :placeholder="$t('nasub.portal.filterType')" @change="table.search()">
            <el-option v-for="tp in typeOptions" :key="tp.value" :label="tp.label" :value="tp.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colStatus')">
          <el-select v-model="table.query.status" class="status-select" @change="table.search()">
            <el-option :label="$t('nasub.channels.enabled')" :value="1" />
            <el-option :label="$t('nasub.channels.disabled')" :value="2" />
            <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
          </el-select>
        </el-form-item>
        <!-- 总代按归属人收窄（family-filter，工作台）：清空 = 全家族（默认） -->
        <el-form-item v-if="showFamilyFilter" :label="$t('nasub.channels.owner')">
          <el-select
            v-model="table.query.user_id"
            clearable
            class="owner-select"
            :placeholder="$t('nasub.channels.allStatus')"
            @change="table.search()"
          >
            <el-option v-if="ownerSelfId > 0" :label="$t('nasub.channels.ownerSelf')" :value="ownerSelfId" />
            <el-option v-for="o in ownerOptions" :key="o.userId" :label="o.username" :value="o.userId" />
          </el-select>
        </el-form-item>
      </template>

      <template #toolbar>
        <el-button :loading="table.loading" @click="refresh">
          {{ $t('nasub.portal.refresh') }}
        </el-button>
        <!-- 失联渠道页专属：全量复刻（一次性批量回读全部站点渠道实况），
             running 时按钮即进度条（每 5s 轮询台账） -->
        <el-button v-if="lostOnly" :loading="resyncRunning" @click="startResyncJob">
          {{ resyncLabel }}
        </el-button>
      </template>

      <!-- 主表列：批次名称。allowDetail=true（管理端）可点开子表渠道明细
           弹窗；false（工作台）名称不可点——渠道明细只在管理端开放。
           列宽收得比整页紧一点：供应商管理页的「渠道管理」弹窗
           （ga-dlg--md 1060）也挂本面板，min 合计不超过弹窗体宽，
           readonly 形态不出现横向滚动 -->
      <el-table-column :label="$t('nasub.supplies.name')" min-width="170" show-overflow-tooltip>
        <template #default="{ row }">
          <el-link
            v-if="allowDetail"
            type="primary"
            :underline="false"
            @click="openDetail(row)"
          >
            {{ row.label }}
          </el-link>
          <span v-else>{{ row.label }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colType')" min-width="90">
        <template #default="{ row }">
          <el-tag type="info" size="small" disable-transitions>{{ typeName(row.type) }}</el-tag>
        </template>
      </el-table-column>
      <!-- 金额三列 = 主表的已用（子表消耗实时汇总）/已结（落库列）/待结（= 已用 − 已结）；
           5 位小数与渠道消耗列同口径。失联渠道页（lostOnly）不渲染——
           该页只对账未收敛批次，列面收窄为 名称/类型/状态/创建时间/归属人 -->
      <el-table-column v-if="!lostOnly" :label="$t('nasub.channels.supplyUsed')" min-width="100">
        <template #default="{ row }">${{ Number(row.used ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <el-table-column v-if="!lostOnly" :label="$t('nasub.channels.supplySettled')" min-width="100">
        <template #default="{ row }">${{ Number(row.settlement ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <el-table-column v-if="!lostOnly" :label="$t('nasub.channels.supplyPending')" min-width="100">
        <template #default="{ row }">${{ Number(row.pending ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <!-- 批次状态：人工启停开关是意图入口（先改主表，子表渠道由推送服务
           级联收敛，CAP 意图先行）；同步链路随后按子渠道实况自动校准本行
           （全关→停用、有一条 want=1 的启用→启用）。只读面（失联渠道页）
           退为标签。表头悬浮提示说明这一跟随语义 -->
      <el-table-column :label="$t('nasub.portal.colStatus')" min-width="80">
        <template #header>
          <el-tooltip placement="top" :show-after="150" :content="$t('nasub.supplies.statusSyncHint')">
            <span class="status-head">{{ $t('nasub.portal.colStatus') }}</span>
          </el-tooltip>
        </template>
        <template #default="{ row }">
          <StatusTag
            v-if="readonly"
            :label-key="row.status === 1 ? 'nasub.channels.enabled' : 'nasub.channels.disabled'"
            :tag="row.status === 1 ? 'success' : 'info'"
          />
          <el-switch
            v-else
            v-model="row.status"
            :active-value="1"
            :inactive-value="2"
            :disabled="toggling"
            @change="onToggle(row, $event)"
          />
        </template>
      </el-table-column>
      <!-- 同步错误：子表渠道在同步链路里的问题汇总（推送未收敛 / 远端上架
           配置不完整 / 站点自动禁用），后端每渠道一条、封顶 20 条——标签给
           计数，悬浮逐行看原因（文案拼装见 constants/channelStatus）；无问题
           批次显示 — -->
      <el-table-column :label="$t('nasub.supplies.syncErrors')" min-width="110">
        <template #default="{ row }">
          <el-tooltip v-if="issueCount(row)" placement="top" :show-after="150">
            <template #content>
              <div v-for="(line, i) in issueLines(row)" :key="i">{{ line }}</div>
              <div v-if="issueCount(row) > issueLines(row).length">
                {{ $t('nasub.supplies.andMore', { n: issueCount(row) - issueLines(row).length }) }}
              </div>
            </template>
            <el-tag :type="issueDanger(row) ? 'danger' : 'warning'" size="small" disable-transitions class="issue-tag">
              {{ $t('nasub.supplies.issueCount', { n: issueCount(row) }) }}
            </el-tag>
          </el-tooltip>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.createdAt')" min-width="140">
        <template #default="{ row }">
          <span v-if="row.created_time">{{ formatTime(row.created_time) }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.owner')" min-width="100">
        <template #default="{ row }">{{ row.owner?.username || row.owner?.admin_username || '—' }}</template>
      </el-table-column>
      <!-- 操作：查看 = 批次配置只读弹窗（提交原样：分类/分组/模型/密钥模式
           /代理/RPM/映射/类型附加字段）；测试 = 随机选该批次的一个渠道/站点
           开测试弹窗。只读面（失联渠道页）整列不渲染，换成补齐入口 -->
      <el-table-column v-if="!readonly" :label="$t('nasub.channels.testActions')" width="130" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" @click="openView(row)">
            {{ $t('nasub.supplies.view') }}
          </el-button>
          <el-button
            link
            type="primary"
            size="small"
            :loading="testingIds.has(row.id)"
            @click="openBatchTest(row)"
          >{{ $t('nasub.channels.test') }}</el-button>
        </template>
      </el-table-column>
      <!-- 失联渠道页（lostOnly）：补齐失败命中——带上批次定位字段跳上号页
           （?retry=），配置沿用主表，密钥重新粘贴 -->
      <el-table-column v-if="lostOnly" :label="$t('nasub.channels.testActions')" width="100" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" @click="goRetry(row)">
            {{ $t('nasub.supplies.retryHits') }}
          </el-button>
        </template>
      </el-table-column>
    </ProTable>

    <!-- 批次查看弹窗（只读）：批次提交时的配置一览，两页共用 -->
    <SupplyViewDialog v-model:visible="view.visible" :supply="view.supply" />

    <!-- 批次明细弹窗：子表渠道（分页查询，操作只有测试）；点批次名称进入
         （仅 allowDetail=true 的管理端挂载）。
         工作台（allowDetail=false）不挂——只看汇总，不允许点进明细；
         失联渠道页（readonly）挂只读形态：明细里同样没有操作 -->
    <SupplyDetailDialog
      v-if="allowDetail"
      v-model:visible="detail.visible"
      :supply="detail.supply"
      :readonly="readonly"
      @changed="refresh"
    />

    <!-- 批次测试弹窗：随机选中的渠道（经 New API 真实链路） -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'

import ProTable from '@/components/ProTable/index.vue'
import StatusTag from '@/components/nasub/StatusTag.vue'
import SupplyViewDialog from '@/components/nasub/SupplyViewDialog.vue'
import SupplyDetailDialog from '@/components/nasub/SupplyDetailDialog.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import { supplySyncIssueCount, supplySyncIssueLines, supplySyncIssueDanger } from '@/constants/channelStatus'
import { useTable } from '@/composables'
import { fmtMinute } from '@/utils/format'
import { ElMessage } from 'element-plus'
import { useUserStore } from '@/stores/user'
import { channelTypeOf, CHANNEL_TYPE_CATALOG } from '@/constants/nasubChannelTypes'
import {
  listSupplies, listChannels, listSubSuppliers, setSupplyStatus,
  startResync, getResyncStatus,
  type SupplyRow, type ChannelItem, type SupplierView, type ResyncJob
} from '@/api/nasub'

/**
 * 管理端「上号」页（/nasub/admin/channels）——主表视图：一次上号提交一行
 * （上传主表 nasub_supply + 子表渠道汇总），点批次名称在弹窗里看并管理该
 * 批次的渠道（子表）。工作台「我的渠道」（/nasub/portal/channels）与供应商
 * 管理页「渠道管理」弹窗（SupplierSuppliesDialog）复用本面板：前者数据由
 * 后端按 Caller 可见集划定（供应商=自己/总代=家族），可选 familyFilter
 * 让总代按归属人收窄到单个子代理；后者传 userId 收窄到单个供应商。失联
 * 渠道页（/nasub/admin/lost-channels）也复用：lostOnly 收窄到未收敛批次 +
 * readonly 整面只读（明细只读）。两侧同一套列/筛选逻辑，不另起一份实现。
 * 差异面只有渠道明细——管理端（allowDetail 默认开）点批次名称进子表明细
 * 弹窗；工作台传 :allow-detail="false" 收掉，只留查看配置/测试/启停。
 */
const route = useRoute()
const router = useRouter()
const { t } = useI18n()

/** 弹窗复用时按供应商收窄；不传 = 管理端全量（后端按调用者可见集兜底）。
 *  allowDetail=false（工作台）：渠道名称不可点、不挂子表明细弹窗——渠道
 *  明细只在管理端开放，工作台只看主表汇总（查看配置/测试/启停不受影响）。
 *  lostOnly=true（失联渠道页）：列表收
 *  窄到「存在主表/子表/远端未收敛渠道」的批次（后端 lost 参数），金额三列
 *  （已用/已结/待结）不渲染——列面只留 名称/类型/状态/创建时间/归属人。readonly
 *  （与 lostOnly 同页）：主表整面只读——状态退为标签、无测试，明细
 *  弹窗同样只读。familyFilter=true（工作台）：总代在搜索区多一个归属人
 *  下拉（自己/名下子供应商），只看单个子代理的批次；普通供应商不渲染。
 *  收窄范围由后端 coversUser 兜底（只放行自己/家族成员，越界 400）。 */
const props = withDefaults(defineProps<{
  userId?: number
  allowDetail?: boolean
  lostOnly?: boolean
  readonly?: boolean
  familyFilter?: boolean
}>(), {
  userId: undefined,
  allowDetail: true,
  lostOnly: false,
  readonly: false,
  familyFilter: false
})

// ---- 总代归属人收窄（familyFilter）：选项 = 自己 + 名下子供应商 ----
const isMaster = useUserStore().roles.includes('nasub_portal_master')
// userId 弹窗已按单个供应商收窄，不再叠归属人下拉
const showFamilyFilter = computed(() => props.familyFilter && isMaster && !props.userId)

const ownerOptions = ref<SupplierView[]>([])
// 自己的 userId：listSubSuppliers 行上的 create_by 即建号总代——列表里取
// 一份；一个子供应商都没有的总代不需要收窄面（下拉直接不渲染）。
const ownerSelfId = ref(0)

watch(showFamilyFilter, v => {
  if (v && ownerOptions.value.length === 0) void loadOwners()
}, { immediate: true })

async function loadOwners() {
  try {
    const res = await listSubSuppliers({ pageIndex: 1, pageSize: 100 })
    const list = (res.data as unknown as { list?: SupplierView[] }).list ?? []
    ownerOptions.value = list
    ownerSelfId.value = list[0]?.createBy || 0
  } catch { /* 拦截器已报错：下拉留空，不挡列表 */ }
}

const typeName = (id: number) => channelTypeOf(id).name
const formatTime = (sec?: number) => (sec ? fmtMinute(sec * 1000) : '—')

// ---- 同步错误列：文案/配色都在 constants/channelStatus（与渠道状态列同一套）----
const issueCount = (row: SupplyRow) => supplySyncIssueCount(row)
const issueLines = (row: SupplyRow) => supplySyncIssueLines(row, (key, params) => t(key, params ?? {}))
const issueDanger = (row: SupplyRow) => supplySyncIssueDanger(row)

// ---- 全量复刻（lostOnly 失联渠道页专属）：按钮 + 进度轮询 + 孤儿清点 ----
// 台账 nasub_resync_job 是事实源：running 时每 5s 轮询，orphan 明细在台账
// 的 JSON 列（[{pool_id,id,name}]），完成后常驻展示直到下一次复刻覆盖。
const resyncJob = ref<ResyncJob | null>(null)
const resyncRunning = computed(() => resyncJob.value?.state === 'running')
const orphans = ref<{ pool_id: number; id: number; name: string }[]>([])
let resyncTimer: ReturnType<typeof setInterval> | undefined

const resyncLabel = computed(() => {
  if (resyncRunning.value && resyncJob.value) {
    return t('nasub.lost.resyncRunning', { done: resyncJob.value.done_pages, total: resyncJob.value.pages })
  }
  return t('nasub.lost.resync')
})

function absorbResyncJob(job: ResyncJob | null) {
  resyncJob.value = job
  let parsed: { pool_id: number; id: number; name: string }[] = []
  try {
    parsed = job?.orphans ? (JSON.parse(job.orphans) as { pool_id: number; id: number; name: string }[]) : []
  } catch { /* 台账列损坏按空处理：展示缺口，不挡列表 */ }
  orphans.value = Array.isArray(parsed) ? parsed : []
  if (job?.state === 'running') {
    if (!resyncTimer) resyncTimer = setInterval(pollResync, 5000)
  } else {
    stopResyncPolling()
  }
}

async function pollResync() {
  try {
    const res = await getResyncStatus()
    const data = res.data as unknown as { job?: ResyncJob }
    absorbResyncJob(data?.job ?? null)
    if (!resyncRunning.value) stopResyncPolling()
  } catch { /* 拦截器已报错：下一拍继续 */ }
}

async function startResyncJob() {
  try {
    const res = await startResync()
    const data = res.data as unknown as { job?: ResyncJob }
    absorbResyncJob(data?.job ?? null)
    ElMessage.success(t('nasub.lost.resyncOk'))
  } catch { /* 拦截器已报错（409 = 已有复刻在进行） */ }
}

function stopResyncPolling() {
  if (resyncTimer) {
    clearInterval(resyncTimer)
    resyncTimer = undefined
  }
}

watch(() => props.lostOnly, v => {
  if (!v) {
    stopResyncPolling()
    resyncJob.value = null
    orphans.value = []
    return
  }
  void pollResync()
}, { immediate: true })
onUnmounted(stopResyncPolling)

// 分类筛选项：全量类型目录（提交时记录的类型号都在其中）
const typeOptions = CHANNEL_TYPE_CATALOG.map(ct => ({ value: ct.id, label: ct.name }))

const table = useTable<SupplyRow, { label?: string; type?: number; status?: number; user_id?: number }>({
  api: async q => {
    const res = await listSupplies({
      // props.userId（弹窗收窄）优先于归属人下拉；后端 coversUser 兜底范围
      user_id: props.userId || q.user_id || undefined,
      label: q.label, type: q.type, status: q.status || undefined,
      lost: props.lostOnly || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({
    // 上号结果卡「去渠道管理」带回的批次名称（keyword）落在批次名称搜索上；
    // user_id = 归属人下拉（总代 family-filter）
    label: (route.query.keyword as string) || undefined, type: undefined, status: 1,
    user_id: undefined
  })
})

function refresh() {
  void table.getList().then(() => {
    // 明细弹窗开着时把汇总条换绑到刷新后的行：弹窗内启停 emit changed 走
    // 到这里，金额与状态计数不换绑会停在开窗那一刻的旧行上。
    if (detail.visible && detail.supply) {
      detail.supply = table.rows.find(r => r.id === detail.supply?.id) || detail.supply
    }
  })
}

// ---- 批次明细弹窗 ----
const detail = reactive<{ visible: boolean; supply: SupplyRow | null }>({ visible: false, supply: null })

function openDetail(row: SupplyRow) {
  detail.supply = row
  detail.visible = true
}

// ---- 批次查看弹窗（只读配置一览） ----
const view = reactive<{ visible: boolean; supply: SupplyRow | null }>({ visible: false, supply: null })

function openView(row: SupplyRow) {
  view.supply = row
  view.visible = true
}

// 补齐失败命中：带上批次定位字段跳上号页（?retry=），配置沿用主表，
// 密钥在目标页重新粘贴后提交——命中渠道挂回本批次，不新建主表行。
function goRetry(row: SupplyRow) {
  void router.push({
    path: '/nasub/admin/upload',
    query: {
      retry: String(row.id),
      type: String(row.type),
      group: String(row.group_id ?? ''),
      label: row.label,
      models: row.models || ''
    }
  })
}

// ---- 批次测试：随机选该批次的一个渠道（随机站点）开测试弹窗 ----
const testingIds = ref(new Set<number>())
const test = ref<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

async function openBatchTest(row: SupplyRow) {
  testingIds.value.add(row.id)
  testingIds.value = new Set(testingIds.value)
  try {
    const res = await listChannels({ supply_id: row.id, pageIndex: 1, pageSize: 100 })
    const targets = (((res.data as unknown as { list?: ChannelItem[] }).list) ?? [])
      .filter(r => r.newapi_channel_id > 0)
    if (targets.length === 0) {
      ElMessage.warning(t('nasub.supplies.testEmpty'))
      return
    }
    // 随机选站点：批次里的渠道分布在各命中站点，抽一枚即可代表这批配置
    const pick = targets[Math.floor(Math.random() * targets.length)]
    test.value = { visible: true, channel: pick }
  } finally {
    testingIds.value.delete(row.id)
    testingIds.value = new Set(testingIds.value)
  }
}

// ---- 批次启停（主表意图先行，子表渠道由 worker 级联收敛） ----
const toggling = ref(false)

function onToggle(row: SupplyRow, on: unknown) {
  return toggleStatus(row, on)
}

async function toggleStatus(row: SupplyRow, on: unknown) {
  const enable = Number(on) === 1
  toggling.value = true
  try {
    const res = await setSupplyStatus(row.id, enable ? 1 : 2)
    const n = (res.data as unknown as { channels?: number })?.channels ?? '?'
    ElMessage.success(t(enable ? 'nasub.supplies.enableOk' : 'nasub.supplies.disableOk', { n }))
  } catch {
    // 回滚开关，不留在错位状态。不再 re-throw：这里没有人接（@change 绑定
    // 就是终点），re-throw 只会变成未处理的 Promise rejection；失败原因由
    // request 拦截器统一弹错。
    row.status = enable ? 2 : 1
  } finally {
    toggling.value = false
    refresh()
  }
}
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

// 失联渠道页的孤儿清点告警（全量复刻清点出的「远端有、本地无归属」渠道）
.resync-orphans { margin-bottom: 12px;
  .orphan-line { line-height: 20px; font-size: 12px; }
}

// 状态筛选下拉
.status-select { width: 130px; }

// 状态列表头的悬浮提示：跟随语义不点开看不出来
.status-head { cursor: help; }

// 归属人筛选下拉（总代 family-filter）
.owner-select { width: 160px; }

// 同步错误计数标签（悬浮看逐渠道原因）
.issue-tag { cursor: help; }
</style>
