<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 未恢复计数条：当前筛选下的 open 条数（有才显示） -->
        <div v-if="openCount > 0" class="open-strip">
          <el-tag type="danger" size="small" disable-transitions>
            {{ $t('nasub.alerts.openCount', { count: openCount }) }}
          </el-tag>
          <span class="form-hint">{{ $t('nasub.alerts.hint') }}</span>
        </div>
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.alerts.status')">
              <el-select v-model="table.query.status" clearable style="width: 140px" @change="search">
                <el-option value="open" :label="$t('nasub.alerts.open')" />
                <el-option value="recovered" :label="$t('nasub.alerts.recovered')" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.alerts.kind')">
              <el-select v-model="table.query.kind" clearable style="width: 160px" @change="search">
                <el-option value="used_quota_drop" :label="$t('nasub.alerts.kindChannel')" />
                <el-option value="quota_per_unit_drop" :label="$t('nasub.alerts.kindPool')" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.alerts.lastSeen')" class="is-wide">
              <el-date-picker v-model="range" type="datetimerange" value-format="X" :clearable="false" @change="search" />
            </el-form-item>
          </template>

          <!-- 状态：未恢复红色常驻，恢复后灰 -->
          <el-table-column :label="$t('nasub.alerts.status')" width="90">
            <template #default="{ row }">
              <el-tag :type="row.recovered ? 'info' : 'danger'" size="small" disable-transitions>
                {{ row.recovered ? $t('nasub.alerts.recovered') : $t('nasub.alerts.open') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.alerts.lastSeen')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.last_seen * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.alerts.kind')" width="130">
            <template #default="{ row }">
              {{ row.kind === 'used_quota_drop' ? $t('nasub.alerts.kindChannel') : $t('nasub.alerts.kindPool') }}
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.alerts.target')" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="target-kind">{{ row.target === 'channel' ? $t('nasub.alerts.targetChannel') : $t('nasub.alerts.targetPool') }}</span>
              {{ targetName(row) }}
            </template>
          </el-table-column>
          <!-- 三列金额均为主站配额单位：基线 / 当前（open 期间最低）/ 最大落差 -->
          <el-table-column :label="$t('nasub.alerts.oldValue')" width="110" align="right">
            <template #default="{ row }">{{ Number(row.old_value).toFixed(2) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.alerts.newValue')" width="110" align="right">
            <template #default="{ row }">{{ Number(row.new_value).toFixed(2) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.alerts.dropValue')" width="100" align="right">
            <template #default="{ row }">
              <span class="drop-num">-{{ Number(row.drop_value).toFixed(2) }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.alerts.count')" prop="count" width="70" align="right" />
          <el-table-column :label="$t('nasub.alerts.firstSeen')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.first_seen * 1000) }}</template>
          </el-table-column>
        </ProTable>
      </el-col>
    </el-row>
  </PageContainer>
</template>

<script setup lang="ts">
import { ref } from 'vue'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { listAlerts, type AlertRow } from '@/api/nasub'

// 数据预警：worker 定期同步发现金额回落（渠道消耗 / 站点额度单位比上次
// 同步变少）即记录，本页只读。回落聚合到同一 open 行（次数/最低值/最大
// 落差），回到基线后自动标记已恢复。金额为主站配额单位。
defineOptions({ name: 'NaSubAlerts' })

const day = 86400
const range = ref<[string, string]>([
  String(Math.floor(Date.now() / 1000 - 30 * day)),
  String(Math.floor(Date.now() / 1000))
])

/** Timestamp to the minute -- sync rounds land on the five-minute grid. */
const fmtMinute = (v: number | string) => {
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

const search = () => table.search()

// ── The list（服务端分页；openCount 为当前筛选下未恢复条数） ────────
const openCount = ref(0)
const table = useTable<AlertRow, { status?: string; kind?: string }>({
  api: async q => {
    const res = await listAlerts({
      status: q.status || undefined,
      kind: q.kind || undefined,
      start: range.value[0], end: range.value[1],
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    openCount.value = Number(res.data?.openCount ?? 0)
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ status: undefined, kind: undefined })
})

// 对象名：渠道预警取推送名、站点预警取站点名；软删渠道名空了兜底显示 id
const targetName = (row: AlertRow) =>
  (row.target === 'channel' ? row.channel_name : row.pool_name) || `#${row.target_id}`
</script>

<style lang="scss" scoped>
// 未恢复计数条
.open-strip {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

// 对象列：类型前缀弱化
.target-kind {
  margin-right: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

// 落差用红显眼（这就是预警本体）
.drop-num {
  color: var(--el-color-danger);
  font-variant-numeric: tabular-nums;
}
</style>
