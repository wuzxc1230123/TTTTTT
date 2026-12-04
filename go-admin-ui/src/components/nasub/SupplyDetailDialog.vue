<template>
  <el-dialog
    v-model="visible"
    :title="supply ? `${$t('nasub.supplies.detailTitle')} · ${supply.label}` : $t('nasub.supplies.detailTitle')"
    width="1000px"
    destroy-on-close
    class="supply-detail-dialog"
  >
    <!-- 主表金额条：已用 = 名下渠道（含软删）消耗实时汇总，已结 = 主表
         落库列（结账回写），待结 = 已用 − 已结；子表渠道行只记消耗 -->
    <div v-if="supply" class="sum-line">
      <span class="sum-item">{{ $t('nasub.channels.supplyKeys') }}: <b>{{ supply.key_count }}</b></span>
      <span class="sum-item">{{ $t('nasub.channels.supplyChannels') }}: <b>{{ supply.channels }}</b></span>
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
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import {
  listChannels, setChannelStatus,
  type ChannelItem, type SupplyRow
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
  }
})

// ---- 子表渠道（服务端分页） ----
const rows = ref<ChannelItem[]>([])
const loading = ref(false)
const pageIndex = ref(1)
const pageSize = 10
const total = ref(0)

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
  emit('changed')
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
