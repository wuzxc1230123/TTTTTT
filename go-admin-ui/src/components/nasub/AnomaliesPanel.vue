<template>
  <div class="anomalies-panel">
    <!-- 同步异常台账：一行 = 一个问题实例（指纹去重，复现只涨次数与最近
         时间）。快照列（批次/渠道/分组/站点/归属人）在发现时刻定格。
         只读：台账由 worker 的同步轮写入，页面没有裁决动作。筛选定版四
         个：时间范围 / 异常类型 / 批次名称 / 渠道名称。 -->
    <ProTable :table="table">
      <template #search>
        <el-form-item :label="$t('nasub.anomalies.timeRange')">
          <el-date-picker
            v-model="range"
            type="datetimerange"
            value-format="X"
            :start-placeholder="$t('nasub.anomalies.startPh')"
            :end-placeholder="$t('nasub.anomalies.endPh')"
            @change="applyRange"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.anomalies.kind')">
          <el-select v-model="table.query.kind" clearable @change="table.search()">
            <el-option-group
              v-for="cat in anomalyCategories"
              :key="cat"
              :label="$t(categoryView(cat)!.labelKey)"
            >
              <el-option
                v-for="k in kindsOf(cat)"
                :key="k"
                :label="$t(anomalyKindView(k).labelKey)"
                :value="k"
              />
            </el-option-group>
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.anomalies.supply')">
          <el-input
            v-model="table.query.supply_label"
            clearable
            :placeholder="$t('nasub.supplies.labelPh')"
            @keyup.enter="table.search()"
            @clear="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.anomalies.channel')">
          <el-input
            v-model="table.query.channel_name"
            clearable
            :placeholder="$t('nasub.anomalies.channelNamePh')"
            @keyup.enter="table.search()"
            @clear="table.search()"
          />
        </el-form-item>
      </template>

      <template #toolbar>
        <el-button :loading="table.loading" @click="refresh">
          {{ $t('nasub.portal.refresh') }}
        </el-button>
      </template>

      <el-table-column :label="$t('nasub.anomalies.lastSeen')" width="165">
        <template #default="{ row }">
          <div>{{ formatAt(row.last_seen_at) }}</div>
          <div class="sub-line">{{ $t('nasub.anomalies.firstSeen') }} {{ formatAt(row.first_seen_at) }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.kind')" min-width="130">
        <template #default="{ row }">
          <el-tag :type="anomalyKindView(row.kind).tag" size="small" disable-transitions>
            {{ anomalyKindLabel(row.kind, t) }}
          </el-tag>
        </template>
      </el-table-column>
      <!-- 类别列：类型的粗分组（后端按 kind 派生随行下发；未知退 —） -->
      <el-table-column :label="$t('nasub.anomalies.category')" min-width="90">
        <template #default="{ row }">
          <el-tag
            v-if="categoryView(row.category)"
            :type="categoryView(row.category)!.tag"
            size="small"
            disable-transitions
          >{{ $t(categoryView(row.category)!.labelKey) }}</el-tag>
          <span v-else>—</span>
        </template>
      </el-table-column>
      <!-- 批次名称与渠道名称分列：批次名是主表自己的名字（读侧按渠道挂
           的批次现解析，批次行没了退 —）；渠道名是推送名，副行保留标识。 -->
      <el-table-column :label="$t('nasub.anomalies.supply')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">{{ row.supply_label || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.channel')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.channel_name }}</div>
          <div class="sub-line">{{ row.channel_label }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.group')" min-width="100" show-overflow-tooltip>
        <template #default="{ row }">{{ row.group_name || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.pool')" min-width="110">
        <template #default="{ row }">{{ row.pool_name || (row.pool_id ? '#' + row.pool_id : '—') }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.owner')" min-width="110">
        <template #default="{ row }">{{ row.owner_name || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.occurrences')" width="90">
        <template #default="{ row }">
          <el-tag :type="row.occurrences > 1 ? 'danger' : 'info'" size="small" disable-transitions>
            × {{ row.occurrences }}
          </el-tag>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty :description="$t('nasub.anomalies.empty')" />
      </template>
    </ProTable>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { fmtMinute } from '@/utils/format'
import { listChannelAnomalies, type ChannelAnomalyRow } from '@/api/nasub'
import {
  anomalyCategories, anomalyKindView, anomalyKindLabel, anomalyCategoryView,
  type AnomalyCategory
} from '@/constants/anomalies'

/**
 * 「同步异常」页（供货管理）：同步轮写进台账的问题清单——消耗变少
 * （quota_drop，账务）、站点模型超出配置（models_mismatch，配置）、远端
 * 已删（remote_deleted，生命周期：站点点读确认渠道行已不存在，本地仍是
 * 「启用」幽灵；批次状态由兜底轮自动翻停）。行上的批次/渠道/分组/站点/
 * 归属人是发现时刻的快照，渠道改名、迁移、删除后仍能定位问题。只读页。
 */
const { t } = useI18n()

// 类型按类别分组进异常类型下拉（group 只做展示，筛选值仍是 kind 本身）。
const kindsOf = (cat: AnomalyCategory) =>
  Object.keys(kindCategoryOf).filter(kind => kindCategoryOf[kind] === cat)
const kindCategoryOf: Record<string, AnomalyCategory> = {
  quota_drop: 'billing', models_mismatch: 'config', remote_deleted: 'lifecycle'
}
const categoryView = anomalyCategoryView

// ---- 四个筛选 ----
// 时间范围打在「最近复现」上（页面按它排序，运营的读序）：value-format="X"
// 让选择器直接产出 unix 秒，含端点，与后端 start_time/end_time 同尺。
const range = ref<[number, number] | null>(null)
function applyRange(v: [number, number] | null) {
  if (v && v[0] && v[1]) {
    table.query.start_time = Number(v[0])
    table.query.end_time = Number(v[1])
  } else {
    table.query.start_time = undefined
    table.query.end_time = undefined
  }
  void table.search()
}

const table = useTable<ChannelAnomalyRow, {
  kind?: string; start_time?: number; end_time?: number
  supply_label?: string; channel_name?: string
}>({
  api: async q => {
    const res = await listChannelAnomalies({
      kind: q.kind || undefined,
      start_time: q.start_time || undefined, end_time: q.end_time || undefined,
      supply_label: (q.supply_label || '').trim() || undefined,
      channel_name: (q.channel_name || '').trim() || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ kind: undefined, start_time: undefined, end_time: undefined,
    supply_label: undefined, channel_name: undefined })
})

function refresh() {
  void table.getList()
}

function formatAt(sec?: number): string {
  return sec ? fmtMinute(sec * 1000) : '—'
}
</script>

<style lang="scss" scoped>
.sub-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
