<template>
  <PageContainer>
    <div class="portal-channels">
      <!-- 统计卡：总数/消耗随当前筛选（usage），待结/已结名下全部 -->
      <ChannelsStats
        :count="usage?.count ?? 0"
        :used-dollar="usage?.used_dollar ?? 0"
        :stale="usage?.stale"
        :pending-usd="settle.pendingUsd"
        :settled-usd="settle.settledUsd"
      />

      <div class="list-head">
        <h2 class="list-title">{{ $t('nasub.portal.title') }}</h2>
        <div class="list-actions">
          <el-button
            v-permisaction="['nasub:channels:add']"
            type="primary"
            @click="addSupply.visible = true"
          >{{ $t('nasub.portal.addSupply') }}</el-button>
          <el-button :loading="table.loading" @click="refresh">
            {{ $t('nasub.portal.refresh') }}
          </el-button>
        </div>
      </div>

      <!-- 筛选：关键字（推送名/标签）/ 渠道类型 / 站点 / 状态，共四项 -->
      <div class="filter-row">
        <el-input
          v-model="table.query.name"
          clearable
          :placeholder="$t('nasub.portal.keywordPh')"
          class="filter-keyword"
          @keyup.enter="table.search()"
          @clear="table.search()"
        />
        <el-select v-model="table.query.type" clearable :placeholder="$t('nasub.portal.filterType')" class="filter-select" @change="table.search()">
          <el-option v-for="tp in typeOptions" :key="tp.value" :label="tp.label" :value="tp.value" />
        </el-select>
        <el-select v-model="table.query.poolId" clearable :placeholder="$t('nasub.channels.pool')" class="filter-select" @change="table.search()">
          <el-option v-for="p in poolOptions" :key="p.id" :label="p.name" :value="p.id" />
        </el-select>
        <el-select v-model="table.query.status" class="filter-select" @change="table.search()">
          <el-option :label="$t('nasub.channels.enabled')" :value="1" />
          <el-option :label="$t('nasub.channels.disabled')" :value="2" />
          <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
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

      <ProTable :table="table" row-key="id" selection :actions-width="210">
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
        <!-- 归属人：总代的渠道视野覆盖名下子供应商（家族经营），该列分辨
             渠道是谁的；普通供应商整列都是自己 -->
        <el-table-column :label="$t('nasub.channels.owner')" min-width="110" show-overflow-tooltip>
          <template #default="{ row }">{{ row.owner?.username || '—' }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.channels.pool')" min-width="110">
          <template #default="{ row }">{{ row.pool_name || (row.pool_id ? '#' + row.pool_id : '—') }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.colModels')" min-width="200" show-overflow-tooltip>
          <template #default="{ row }">{{ row.models || '—' }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.colStatus')" min-width="170">
          <template #default="{ row }">
            <ChannelStatusCell
              :row="row"
              with-switch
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
        <template #actions="{ row }">
          <el-button
            v-if="row.push_state === 'failed'"
            link
            type="warning"
            @click="retryRow(row)"
          >{{ $t('nasub.channels.retry') }}</el-button>
          <el-button link type="primary" @click="openTest(row)">{{ $t('nasub.channels.test') }}</el-button>
          <!-- 未推送上站点的渠道远端还没有日志，账单无从读起 -->
          <el-button
            v-if="row.newapi_channel_id > 0"
            link
            type="primary"
            @click="openBill(row)"
          >{{ $t('nasub.portal.bill') }}</el-button>
          <el-button link type="primary" @click="openEdit(row)">{{ $t('nasub.channels.keyAction') }}</el-button>
        </template>
        <template #empty>
          <el-empty
            :description="hasFilter ? $t('nasub.portal.emptyFiltered') : $t('nasub.portal.emptyTitle')"
          >
            <el-button v-if="!hasFilter" v-permisaction="['nasub:channels:add']" type="primary" @click="addSupply.visible = true">
              {{ $t('nasub.portal.addSupply') }}
            </el-button>
            <el-button v-else link @click="clearFilters">{{ $t('nasub.portal.clearFilters') }}</el-button>
          </el-empty>
        </template>
      </ProTable>
    </div>

    <!-- 修改渠道（共享弹窗，供应商形态：只带动态字段） -->
    <ChannelEditDialog ref="editRef" v-model:visible="editVisible" @saved="refresh" />

    <!-- 添加供货：弹窗形态（与修改同款交互，不再跳转独立页）；供应商端
         免 proof，保存成功刷新列表 -->
    <AddSupplyDialog v-model:visible="addSupply.visible" :admin="false" @saved="refresh" />

    <!-- 渠道测试（模型级批量测试弹窗，复用旧组件） -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />

    <!-- 实时账单（单渠道弹窗，参考实时账单面板；渠道/站点随行带入） -->
    <ChannelBillDialog v-model:visible="bill.visible" :channel="bill.channel" />

    <!-- 供应商启停回退补验的 proof 弹窗 -->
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
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import ChannelsStats from '@/components/nasub/ChannelsStats.vue'
import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import ChannelEditDialog from '@/components/nasub/ChannelEditDialog.vue'
import AddSupplyDialog from '@/components/nasub/AddSupplyDialog.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import ChannelBillDialog from '@/components/nasub/ChannelBillDialog.vue'
import ChannelDetailDialog from '@/components/nasub/ChannelDetailDialog.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useTable } from '@/composables'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import { isPushing } from '@/constants/channelStatus'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listChannels, listChannelTypes, listPoolNames, getOwnSettlements,
  setChannelStatus, retryPlacement, testChannel,
  type ChannelItem, type ChannelTypeView, type OwnSettlements
} from '@/api/nasub'

/**
 * 供应商工作台「我的渠道」（portal-ux-refactor P1-2 的列表侧落地）：
 * 统计卡 + 精简列表（状态列为开关，参考后台面板；推送/警示以叠加标签说清），
 * 手动刷新 + 仅推送中的行轮询；行操作 测试/修改/重试，详情弹窗；
 * 勾选后批量测试与批量启停。分组视图待后端聚合接口（设计 §4.4 决策 D2），
 * 本页先以列表视图呈现。供应商自助启停（决策 D1）：接口与 casbin 早已授给工作台角色。
 */
defineOptions({ name: 'NaSubPortalChannels' })

const addSupply = reactive({ visible: false })

const route = useRoute()
const router = useRouter()
const { t } = useI18n()

const typeName = (id: number) => channelTypeOf(id).name

const formatTime = (sec?: number) => (sec ? new Date(sec * 1000).toLocaleString() : '—')

// ---- 列表（默认仅启用，服务端分页；usage 汇总随页带回） ----
// api 在闭包里映射参数：后端读 pool_id / type；usage 只有最后一次请求能写
// （筛选与轮询交叠时，过期响应的汇总会压住新数字——那是结算读的数）
const usage = ref<{ count: number; used_dollar: number; stale?: boolean } | null>(null)
let usageReqSeq = 0

const table = useTable<ChannelItem, { name?: string; type?: number; poolId?: number; status?: number }>({
  api: async q => {
    const seq = ++usageReqSeq
    const res = await listChannels({
      name: q.name, type: q.type, pool_id: q.poolId, status: q.status,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    if (seq === usageReqSeq) {
      const page = (res.data ?? {}) as { usage?: { count: number; used_dollar: number; stale?: boolean }}
      usage.value = page.usage ?? null
    }
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({
    name: (route.query.keyword as string) || undefined,
    type: undefined, poolId: undefined, status: 1
  })
})

const hasFilter = computed(() =>
  !!(table.query.name || table.query.type || table.query.poolId || (table.query.status !== 1)))

// ---- 筛选选项 ----
const typeOptions = ref<{ value: number; label: string }[]>([])
const poolOptions = ref<{ id: number; name: string }[]>([])

onMounted(async() => {
  const [typesRes, poolsRes, settleRes] = await Promise.all([
    listChannelTypes().catch(() => null),
    listPoolNames().catch(() => null),
    getOwnSettlements().catch(() => null)
  ])
  if (typesRes) {
    const rows = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
    const seen = new Map<number, string>()
    for (const tp of rows) if (!seen.has(tp.type)) seen.set(tp.type, typeName(tp.type))
    typeOptions.value = [...seen.entries()].map(([value, label]) => ({ value, label }))
  }
  if (poolsRes) {
    poolOptions.value = ((poolsRes as unknown as { data: { id: number; name: string }[] }).data) ?? []
  }
  if (settleRes) {
    const data = (settleRes.data ?? {}) as OwnSettlements
    settle.pendingUsd = data.pendingUsd ?? 0
    settle.settledUsd = data.settledUsd ?? 0
  }
})

const settle = reactive({ pendingUsd: 0, settledUsd: 0 })

// ---- 刷新策略：手动优先；存在推送中的行时 5s 轮询，全部落定或 2 分钟即停 ----
const POLL_MS = 5000
const POLL_MAX = 120000
let pollTimer: ReturnType<typeof setInterval> | null = null
let pollStartedAt = 0

function anyPushing(): boolean {
  return (table.rows ?? []).some(r => isPushing(r))
}

function ensurePoll() {
  if (pollTimer || !anyPushing()) return
  pollStartedAt = Date.now()
  pollTimer = setInterval(() => {
    if (!anyPushing() || Date.now() - pollStartedAt > POLL_MAX) {
      stopPoll()
      return
    }
    void table.getList()
  }, POLL_MS)
}

function stopPoll() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

onBeforeUnmount(stopPoll)

// 每次拉取都可能改变「是否有推送中行」；rows 替换即触发
watch(() => table.rows, () => ensurePoll())

function refresh() {
  void table.getList()
}

// ---- 禁用失败的持久警示（跨刷新记忆，禁用成功解除；与后台面板同源） ----
const LS_DISABLE_FAILED = 'nasub-disable-failed'
const loadDisableFailed = (): number[] => {
  try {
    const v = JSON.parse(localStorage.getItem(LS_DISABLE_FAILED) || '[]')
    return Array.isArray(v) ? v : []
  } catch {
    return []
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

// ---- 行操作 ----
const toggling = ref(false)

/** 供应商自助启停（决策 D1）：接口豁免 proof，会话过期被拒时回退补验。
 *  状态列开关显式给出目标态；弹窗等入口缺省取「当前非启用即启用」。 */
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
      // 远端平台对登录凭据账号的禁用拒绝 → 持久警示（同后台面板）
      if (/Suppliers cannot|manually disable/i.test(msg)) {
        rememberDisableFailed(row.id)
        ElMessage({ message: t('nasub.channels.platformManagedBlock'), type: 'warning', duration: 6000, showClose: true })
        return
      }
      throw e
    } finally {
      toggling.value = false
      await table.getList()
    }
  }
  // 平台管控站点的禁用大概率被远端拒：先提示再试，结果自己说话
  void run('')
}

const { withProof, proof, proofRun } = useProof('channel.save')

async function retryRow(row: ChannelItem) {
  const poolId = row.placements?.[0]?.pool_id
  if (!poolId) return
  await retryPlacement(row.id, poolId)
  ElMessage.success(t('nasub.channels.retryOk'))
  await table.getList()
}

// ---- 弹窗 ----
const editVisible = ref(false)
const editRef = ref<{ open: (row: ChannelItem) => void } | null>(null)

function openEdit(row: ChannelItem) {
  editRef.value?.open(row)
}

const test = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openTest(row: ChannelItem) {
  test.channel = row
  test.visible = true
}

const bill = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openBill(row: ChannelItem) {
  bill.channel = row
  bill.visible = true
}

const detail = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openDetail(row: ChannelItem) {
  detail.channel = row
  detail.visible = true
}

// ---- 批量操作：勾选渠道并发 5 逐个调用，汇总成功/失败数 ----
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
 * 警示计失败；proof 被拒（管理员误入工作台页）整批回退补验重跑。
 * 已是目标态的行跳过，不空发请求。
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

// ---- 空态与导航 ----
function clearFilters() {
  table.query.name = undefined
  table.query.type = undefined
  table.query.poolId = undefined
  table.query.status = 1
  if (route.query.keyword) {
    void router.replace({ path: route.path })
  }
  void table.search()
}
</script>

<style lang="scss" scoped>
.portal-channels { width: 100%; }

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
