<template>
  <div class="anomalies-panel">
    <!-- 同步异常台账：一行 = 一个问题实例（指纹去重，复现只涨次数与最近
         时间）。快照列（渠道/标识/分组/站点/归属人）在发现时刻定格；证据
         列展开 detail JSON（消耗 old→new / 配置外模型清单）。只读：台账由
         worker 的同步轮写入，页面没有裁决动作。 -->
    <ProTable :table="table">
      <template #search>
        <el-form-item :label="$t('nasub.anomalies.kind')">
          <el-select v-model="table.query.kind" clearable @change="table.search()">
            <el-option :label="$t('nasub.anomalies.kindQuota')" value="quota_drop" />
            <el-option :label="$t('nasub.anomalies.kindModels')" value="models_mismatch" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.pool')">
          <el-select v-model="table.query.pool_id" clearable filterable @change="table.search()">
            <el-option v-for="p in pools" :key="p.id" :label="p.name" :value="p.id" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.label')">
          <el-input
            v-model="table.query.label"
            clearable
            :placeholder="$t('nasub.supplies.labelPh')"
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
          <el-tag :type="kindTag(row.kind)" size="small" disable-transitions>{{ kindLabel(row.kind) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.name')" min-width="200" show-overflow-tooltip>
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
      <!-- 证据列：消耗变少 old→new；模型超出配置列出配置外模型。JSON 解析
           失败（异常证据不可读）时原样透出，不给静默吞掉。 -->
      <el-table-column :label="$t('nasub.anomalies.evidence')" min-width="220">
        <template #default="{ row }">
          <template v-if="evidenceOf(row)">
            <span v-if="row.kind === 'quota_drop'" class="evidence">
              {{ $t('nasub.anomalies.evidenceQuota', { old: evidenceOf(row)!.old, now: evidenceOf(row)!.new }) }}
            </span>
            <template v-else>
              <el-tooltip :content="(evidenceOf(row)!.extra || []).join(', ')" placement="top">
                <span class="evidence">
                  {{ $t('nasub.anomalies.evidenceModels', { count: (evidenceOf(row)!.extra || []).length, models: (evidenceOf(row)!.extra || []).join(', ') }) }}
                </span>
              </el-tooltip>
            </template>
          </template>
          <span v-else class="evidence">{{ row.detail }}</span>
        </template>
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
import { listChannelAnomalies, listPoolNames, type ChannelAnomalyRow, type PoolName } from '@/api/nasub'

/**
 * 「同步异常」页（供货管理）：同步轮写进台账的问题清单——消耗变少
 * （quota_drop，站点计数被清零或渠道被带外重建）与站点模型超出配置
 * （models_mismatch，远端 models 比我方 spec 多出模型）。行上的渠道/分组/
 * 站点/归属人是发现时刻的快照，渠道改名、迁移、删除后仍能定位问题。
 * 只读页：台账由 worker 写入，这里没有裁决动作。
 */
const { t } = useI18n()

const pools = ref<PoolName[]>([])

const table = useTable<ChannelAnomalyRow, { kind?: string; pool_id?: number; label?: string }>({
  api: async q => {
    const res = await listChannelAnomalies({
      kind: q.kind || undefined, pool_id: q.pool_id || undefined,
      label: (q.label || '').trim() || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ kind: undefined, pool_id: undefined, label: undefined })
})

void listPoolNames().then(res => { pools.value = res.data ?? [] }).catch(() => { /* 拦截器已报错：站点筛选退化不可用 */ })

function refresh() {
  void table.getList()
}

/** 证据 JSON 的读取：不可读的 detail 返回 undefined，模板退原样透出。 */
function evidenceOf(row: ChannelAnomalyRow): { old?: number; new?: number; extra?: string[] } | undefined {
  try {
    return JSON.parse(row.detail || '') as { old?: number; new?: number; extra?: string[] }
  } catch {
    return undefined
  }
}

function kindLabel(kind: string): string {
  return kind === 'quota_drop' ? t('nasub.anomalies.kindQuota')
    : kind === 'models_mismatch' ? t('nasub.anomalies.kindModels') : kind
}

function kindTag(kind: string): 'danger' | 'warning' {
  return kind === 'quota_drop' ? 'danger' : 'warning'
}

function formatAt(sec?: number): string {
  return sec ? new Date(sec * 1000).toLocaleString() : '—'
}
</script>

<style lang="scss" scoped>
.sub-line {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.evidence {
  font-size: 12px;
  color: var(--el-text-color-regular);
  word-break: break-all;
}
</style>
