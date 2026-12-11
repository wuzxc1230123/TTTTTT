<template>
  <div class="anomaly-alerts-panel">
    <ProTable :table="table" row-key="id">
      <template #search>
        <el-form-item :label="$t('nasub.anomalies.timeRange')">
          <el-date-picker
            v-model="table.query.timeRange"
            type="datetimerange"
            value-format="X"
            clearable
            @change="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.anomalies.category')">
          <el-select v-model="table.query.category" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="cat in anomalyCategories" :key="cat" :label="$t(categoryView(cat)!.labelKey)" :value="cat" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.anomalies.kind')">
          <!-- 类型按类别分组进下拉（group 只做展示，筛选值仍是 kind 本身） -->
          <el-select v-model="table.query.kind" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option-group
              v-for="cat in visibleCats"
              :key="cat"
              :label="$t(categoryView(cat)!.labelKey)"
            >
              <el-option
                v-for="k in anomalyKindsOf(cat)"
                :key="k"
                :label="$t(anomalyKindView(k).labelKey)"
                :value="k"
              />
            </el-option-group>
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.anomalies.status')">
          <!-- 缺省只看活跃：台账的历史价值在「已平息」切换里，不在默认视图 -->
          <el-select v-model="table.query.status">
            <el-option :label="$t('nasub.anomalies.statusOpen')" value="open" />
            <el-option :label="$t('nasub.anomalies.statusResolved')" value="resolved" />
            <el-option :label="$t('nasub.anomalies.statusAll')" value="all" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.supplier')">
          <el-input v-model="table.query.owner" clearable :placeholder="$t('nasub.keysAdmin.ownerPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.anomalies.lastSeen')" width="165">
        <template #default="{ row }">
          <div>
            <DateCell :value="row.lastSeenAt ? row.lastSeenAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
          </div>
          <div class="sub-line">{{ $t('nasub.anomalies.firstSeen') }} {{ formatAt(row.firstSeenAt) }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.kind')" min-width="120">
        <template #default="{ row }">
          <el-tooltip :disabled="!evidenceOf(row)" :content="evidenceOf(row) || ''" placement="top">
            <el-tag :type="anomalyKindView(row.kind).tag" size="small">{{ anomalyKindLabel(row.kind, t) }}</el-tag>
          </el-tooltip>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.channel')" prop="channelName" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ row.channelName || (row.rowId ? '—' : $t('nasub.anomalies.siteLevel')) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colSite')" prop="siteName" min-width="100" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.uploadKeys.label')" prop="label" min-width="130" show-overflow-tooltip>
        <template #default="{ row }">{{ row.label || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.supplier')" prop="ownerName" min-width="100" show-overflow-tooltip>
        <template #default="{ row }">{{ row.ownerName || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.occurrences')" width="80">
        <template #default="{ row }">
          <el-tag :type="row.occurrences > 1 ? 'danger' : 'info'" size="small">× {{ row.occurrences }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.anomalies.colState')" width="90">
        <template #default="{ row }">
          <el-tag v-if="row.resolved" type="info" size="small">{{ $t('nasub.anomalies.statusResolved') }}</el-tag>
          <el-tag v-else type="danger" size="small">{{ $t('nasub.anomalies.statusOpen') }}</el-tag>
        </template>
      </el-table-column>

      <template #empty>
        <div class="muted">{{ $t('nasub.anomalies.empty') }}</div>
      </template>
    </ProTable>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import { fmtMinute } from '@/utils/format'
import { useTable } from '@/composables'
import { listAnomalies } from '@/api/nasub'
import type { AdminKeyAnomalyItem } from '@/api/nasub/adminAnomalies'
import {
  anomalyCategories, anomalyKindsOf, anomalyKindView, anomalyKindLabel, anomalyCategoryView,
  type AnomalyCategory
} from '@/constants/anomalies'

/**
 * 后台「渠道预警」面板（配置与运维目录）：worker 轮次写入的预警台账——
 * 一行 = 一个问题实例（指纹去重，复现只涨次数与最近时间；快照列在发现
 * 时刻定格，渠道改名/撤下后仍能定位问题；条件消失自动销警，已平息历史
 * 保留可查）。搜索六条件：时间范围（最近复现）、类别、类型（按类别分组）、
 * 状态（缺省只看活跃）、供应商/标签（快照列模糊）；八列清单（最近复现/
 * 类型/渠道名/站点/标签/供应商/次数/状态）。只读：台账由 worker 写入，
 * 处置手段在渠道管理页与密钥管理页。与失联渠道页同源互补：失联页答
 * 「现在有什么不一致」，这里答「什么时候开始、复现多少次、是否平息」。
 */
defineOptions({ name: 'NaSubAnomalyAlertsPanel' })

const { t } = useI18n()

// 类型下拉随已选类别收窄（未选类别 = 全部三类都进分组）
const visibleCats = computed<AnomalyCategory[]>(() => {
  const chosen = table.query.category as AnomalyCategory | undefined
  return chosen ? [chosen] : anomalyCategories
})

const categoryView = anomalyCategoryView
const formatAt = (unix?: number) => (unix ? fmtMinute(unix * 1000) : '—')

// 现场证据摘一行给类型胶囊的 tooltip：detail 是后端的 JSON 串，取 lastError
// 为主（stuck 类最有用的字段），解析失败退空（tooltip 关闭）
const evidenceOf = (row: AdminKeyAnomalyItem): string => {
  try {
    const d = JSON.parse(row.detail || '{}') as { lastError?: string; attempts?: number }
    const parts: string[] = []
    if (d.lastError) parts.push(d.lastError)
    if (d.attempts) parts.push(`attempts=${d.attempts}`)
    return parts.join(' · ')
  } catch {
    return ''
  }
}

const table = useTable<AdminKeyAnomalyItem, {
  status: string
  category?: string
  kind?: string
  owner?: string
  label?: string
  /** [起, 止] unix 秒字符串（value-format X）；空 = 不限 */
  timeRange?: [string, string] | null
}>({
  api: q => listAnomalies({
    status: q.status || 'open', category: q.category || undefined, kind: q.kind || undefined,
    owner: q.owner?.trim() || undefined, label: q.label?.trim() || undefined,
    start: q.timeRange?.[0] ? Number(q.timeRange[0]) : undefined,
    end: q.timeRange?.[1] ? Number(q.timeRange[1]) : undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({
    status: 'open', category: undefined, kind: undefined,
    owner: undefined, label: undefined, timeRange: undefined
  })
})
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.sub-line { font-size: 12px; color: var(--el-text-color-secondary); }
</style>
