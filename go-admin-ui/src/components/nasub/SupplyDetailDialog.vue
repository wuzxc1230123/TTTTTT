<template>
  <el-dialog
    v-model="visible"
    :title="supply ? `${$t('nasub.supplies.detailTitle')} · ${supply.label}` : $t('nasub.supplies.detailTitle')"
    width="1000px"
    destroy-on-close
    class="supply-detail-dialog"
  >
    <!-- 主表金额条：已用 = 名下渠道（含软删）消耗实时汇总，已结 = 主表
         落库列（结账回写），待结 = 已用 − 已结；子表渠道行只记消耗。
         状态统计 = 子表渠道按状态的计数（服务端 status_counts，全量口径
         不分页；只列非零档，空批次退化「—」） -->
    <div v-if="supply" class="sum-line">
      <span class="sum-item">{{ $t('nasub.channels.supplyKeys') }}: <b>{{ supply.key_count }}</b></span>
      <span class="sum-item">{{ $t('nasub.channels.supplyChannels') }}: <b>{{ supply.channels }}</b></span>
      <span v-if="statusSummary" class="sum-item">{{ $t('nasub.channels.supplyStatusCounts') }}: <b>{{ statusSummary }}</b></span>
      <span class="sum-item">{{ $t('nasub.channels.supplyUsed') }}: <b>${{ Number(supply.used ?? 0).toFixed(5) }}</b></span>
      <span class="sum-item">{{ $t('nasub.channels.supplySettled') }}: <b>${{ Number(supply.settlement ?? 0).toFixed(5) }}</b></span>
      <span class="sum-item">{{ $t('nasub.channels.supplyPending') }}: <b>${{ Number(supply.pending ?? 0).toFixed(5) }}</b></span>
    </div>

    <el-table v-loading="loading" :data="rows" row-key="id" size="small">
      <el-table-column :label="$t('nasub.channels.channelId')" min-width="110">
        <template #default="{ row }">
          <div>{{ row.id }}</div>
          <div v-if="row.newapi_channel_id" class="remote-id">{{ $t('nasub.channels.remoteId') }} {{ row.newapi_channel_id }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.name')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.name }}</div>
          <div v-if="row.label" class="label-line">{{ row.label }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.pool')" min-width="110">
        <template #default="{ row }">{{ row.pool_name || (row.pool_id ? '#' + row.pool_id : '—') }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.template')" min-width="120" show-overflow-tooltip>
        <template #default="{ row }">{{ row.template_name || '—' }}</template>
      </el-table-column>
      <!-- 上传模型 = 上号冻结的交集（models_upload，编辑/同步不改）；次行
           「当前」= 最近同步的现值（models_synced），只在两者分叉时显示 -->
      <el-table-column :label="$t('nasub.channels.uploadedModels')" min-width="110">
        <template #default="{ row }">
          <template v-if="row.uploaded_models">
            <el-tooltip :content="row.uploaded_models" placement="top">
              <span>{{ $t('nasub.portal.modelCount', { count: modelCount(row.uploaded_models) }) }}</span>
            </el-tooltip>
            <el-tooltip
              v-if="row.synced_models && row.synced_models !== row.uploaded_models"
              :content="row.synced_models"
              placement="top"
            >
              <div class="label-line">
                {{ $t('nasub.channels.syncedModels') }} {{ $t('nasub.portal.modelCount', { count: modelCount(row.synced_models) }) }}
              </div>
            </el-tooltip>
          </template>
          <span v-else>—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colStatus')" min-width="120">
        <template #default="{ row }">
          <!-- 只读（失联渠道页）：纯状态标签 + 叠加标记，无启停开关 -->
          <ChannelStatusCell
            :row="row"
            :with-switch="!readonly"
            :switch-disabled="toggling"
            :disable-failed="disableFailed.includes(row.id)"
            @toggle="enable => toggleRow(row, enable)"
          />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="100">
        <template #default="{ row }">${{ Number(row.used_dollar ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <!-- 失联渠道页（readonly）：来源列 + 裁决动作（以站点为准 / 以本系统为准） -->
      <el-table-column v-if="readonly" :label="$t('nasub.channels.lostSource')" min-width="160">
        <template #default="{ row }">
          <template v-if="lostOf(row)">
            <el-tag :type="lostTagType(lostOf(row)!.lost_source)" size="small">{{ lostLabel(lostOf(row)!.lost_source) }}</el-tag>
            <div v-if="lostOf(row)!.external_by" class="label-line">
              {{ $t('nasub.channels.lostBy') }} {{ lostOf(row)!.external_by }}
              <span v-if="lostOf(row)!.external_at"> · {{ formatAt(lostOf(row)!.external_at) }}</span>
            </div>
          </template>
          <span v-else>—</span>
        </template>
      </el-table-column>
      <el-table-column v-if="readonly" :label="$t('nasub.channels.testActions')" width="160">
        <template #default="{ row }">
          <template v-if="lostOf(row)">
            <el-button
              v-if="lostOf(row)!.lost_source === 'external' || lostOf(row)!.lost_source === 'batch_diverged' || lostOf(row)!.lost_source === 'auto_disabled'"
              link
              type="primary"
              size="small"
              @click="adopt(row)"
            >{{ $t('nasub.channels.adoptRemote') }}</el-button>
            <el-button link type="primary" size="small" @click="reassert(row)">
              {{ $t('nasub.channels.reassertIntent') }}
            </el-button>
          </template>
        </template>
      </el-table-column>
      <el-table-column v-if="!readonly" :label="$t('nasub.channels.testActions')" width="90">
        <template #default="{ row }">
          <el-button link type="primary" size="small" @click="openTest(row)">{{ $t('nasub.channels.test') }}</el-button>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty :description="$t('nasub.portal.emptyFiltered')" />
      </template>
    </el-table>

    <!-- 服务端分页：明细按 supply_id 取本页渠道 -->
    <el-pagination
      v-model:current-page="pageIndex"
      :page-size="pageSize"
      :total="total"
      layout="total, prev, pager, next"
      class="detail-pager"
      @current-change="load"
    />

    <!-- 渠道测试（只读模式不挂） -->
    <ChannelTestDialog v-if="!readonly" v-model:visible="test.visible" :channel="test.channel" />
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import {
  listChannels, setChannelStatus, listLostSync, adoptRemoteChannel, reassertChannelStatus,
  type ChannelItem, type SupplyRow, type LostChannel
} from '@/api/nasub'

/**
 * 批次渠道明细弹窗（管理端「渠道管理」主表页的子表视图）：一次提交的所有
 * 渠道在这里查看与运维——服务端分页查询，操作只有测试；状态列的启停开关
 * 与渠道管理页同一套语义（先推 new-api 再落库）。动作后会回读并 emit
 * changed，让主表行的金额汇总跟着刷新。readonly（失联渠道页）时整弹窗
 * 只读：状态列退为标签、无测试按钮、不挂测试弹窗。
 */
const props = withDefaults(defineProps<{ visible: boolean; supply: SupplyRow | null; readonly?: boolean }>(), {
  readonly: false
})
const emit = defineEmits<{ 'update:visible': [value: boolean]; changed: [] }>()

const { t } = useI18n()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
  if (v && props.supply) {
    pageIndex.value = 1
    void load()
    void loadLost()
  }
})

// ---- 汇总条的状态统计：status_counts 是批次全量计数（服务端 GROUP BY，
// 不随子表分页截断），只列非零档，固定 启用 → 停用 → 自动禁用 顺序 ----
const statusSummary = computed(() => {
  const counts = props.supply?.status_counts ?? {}
  const parts: string[] = []
  for (const [key, labelKey] of [
    ['1', 'nasub.channels.enabled'],
    ['2', 'nasub.channels.disabled'],
    ['3', 'nasub.channels.autoDisabledBrief']
  ] as const) {
    const n = Number(counts[key] ?? 0)
    if (n > 0) parts.push(`${t(labelKey)} ${n}`)
  }
  return parts.join(' · ')
})

// ---- 子表渠道（服务端分页） ----
const rows = ref<ChannelItem[]>([])
const loading = ref(false)
const pageIndex = ref(1)
const pageSize = 10
const total = ref(0)

/** 逗号分隔模型清单的个数（上传/当前两口径共用；与渠道页 modelCount 同尺）。 */
function modelCount(list?: string): number {
  return (list || '').split(',').map(s => s.trim()).filter(Boolean).length
}

async function load() {
  if (!props.supply) return
  loading.value = true
  try {
    const res = await listChannels({
      supply_id: props.supply.id, pageIndex: pageIndex.value, pageSize
    })
    const data = (res.data as unknown as { list?: ChannelItem[]; count?: number }) ?? {}
    rows.value = data.list ?? []
    total.value = data.count ?? 0
  } catch { /* 拦截器已报错，弹窗内留空态 */ } finally {
    loading.value = false
  }
}

function onMutated() {
  // The switch reads row.status off these rows: without a reload it kept
  // showing the state before the toggle until the dialog was reopened.
  void load()
  emit('changed')
}

// ---- 失联来源（readonly/失联渠道页）：对账清单按渠道 id 合并进来，来源列
// 与裁决动作（以站点为准 / 以本系统为准）都从这里读。 ----
const lostBy = ref<Record<number, LostChannel>>({})

async function loadLost() {
  if (!props.readonly) return
  try {
    const res = await listLostSync()
    const data = (res.data as unknown as { list?: LostChannel[] }) ?? {}
    const map: Record<number, LostChannel> = {}
    for (const r of data.list ?? []) map[r.id] = r
    lostBy.value = map
  } catch { /* 拦截器已报错：来源列退化为空 */ }
}

function lostOf(row: ChannelItem): LostChannel | undefined {
  return lostBy.value[row.id]
}

function lostLabel(s: string): string {
  const key = ({ push_pending: 'sourcePushPending', external: 'sourceExternal',
    auto_disabled: 'sourceAutoDisabled', batch_diverged: 'sourceBatchDiverged' } as Record<string, string>)[s]
  return t(`nasub.channels.${key || 'sourceUnknown'}`)
}

function lostTagType(s: string): 'warning' | 'danger' | 'primary' | 'info' {
  switch (s) {
    case 'push_pending': return 'warning'
    case 'external': return 'danger'
    case 'batch_diverged': return 'primary'
    default: return 'info'
  }
}

function formatAt(ts?: number): string {
  return ts ? new Date(ts * 1000).toLocaleString() : ''
}

async function adopt(row: ChannelItem) {
  await adoptRemoteChannel(row.id)
  ElMessage.success(t('nasub.channels.adoptOk'))
  await refreshLost()
}

async function reassert(row: ChannelItem) {
  await reassertChannelStatus(row.id)
  ElMessage.success(t('nasub.channels.reassertOk'))
  await refreshLost()
}

async function refreshLost() {
  await load()
  await loadLost()
}

// ---- 启停（与渠道管理页同一套：先推远端再落库） ----
const toggling = ref(false)
const disableFailed = ref<number[]>([])

async function toggleRow(row: ChannelItem, enable = row.status !== 1) {
  toggling.value = true
  try {
    await setChannelStatus(row.id, enable ? 1 : 2)
    ElMessage.success(t(enable ? 'nasub.channels.enableOk' : 'nasub.channels.disableOk'))
    disableFailed.value = disableFailed.value.filter(x => x !== row.id)
  } catch(e) {
    if (/Suppliers cannot|manually disable/i.test(String((e as Error)?.message || ''))) {
      if (!disableFailed.value.includes(row.id)) disableFailed.value.push(row.id)
      ElMessage({ message: t('nasub.channels.platformManagedBlock'), type: 'warning', duration: 6000, showClose: true })
      return
    }
    throw e
  } finally {
    toggling.value = false
    onMutated()
  }
}

const test = ref<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function openTest(row: ChannelItem) {
  test.value = { visible: true, channel: row }
}
</script>

<style lang="scss" scoped>
.sum-line {
  display: flex;
  flex-wrap: wrap;
  gap: 18px;
  margin-bottom: 14px;
  padding: 10px 14px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
  font-size: 13px;
  color: var(--el-text-color-secondary);

  b {
    color: var(--el-text-color-primary);
    font-weight: 600;
    margin-left: 4px;
  }
}

.remote-id,
.label-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.detail-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}
</style>
