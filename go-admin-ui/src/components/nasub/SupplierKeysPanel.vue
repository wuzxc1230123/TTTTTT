<template>
  <div class="supplier-keys-panel">
    <!-- 名下全家（含子供应商）的提交清单：供应商视角的后台运维面，一行一
         次提交；筛选与操作口径和后台密钥管理页同款（范围固定在本家） -->
    <ProTable :table="table" row-key="submitId" :panels="false">
      <template #search>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.uploadKeys.searchLabelPh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select v-model="table.query.channelType" clearable :placeholder="$t('nasub.uploadKeys.stateAll')">
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <!-- 状态与整批启停同一聚合口径：批内任一密钥停用即整批算停用 -->
        <el-form-item :label="$t('nasub.uploadKeys.colStatus2')">
          <el-select v-model="table.query.status">
            <el-option :label="$t('nasub.keysPortal.statusAll')" :value="0" />
            <el-option :label="$t('nasub.keysPortal.statusEnabled')" :value="1" />
            <el-option :label="$t('nasub.keysPortal.statusDisabled')" :value="2" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.requestLogs.time')" class="is-wide">
          <el-date-picker
            v-model="table.query.timeRange"
            type="datetimerange"
            value-format="X"
            clearable
            @change="table.search()"
          />
        </el-form-item>
      </template>

      <!-- 标签只作展示：明细入口挪到操作列「渠道管理」（与后台密钥管理页同款） -->
      <el-table-column :label="$t('nasub.uploadKeys.colLabel')" prop="label" min-width="200" show-overflow-tooltip fixed="left">
        <template #default="{ row }">
          <span class="label-cell">{{ row.label }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colType')" prop="channelType" min-width="120" show-overflow-tooltip>
        <template #default="{ row }">{{ typeName(row.channelType) }}</template>
      </el-table-column>
      <!-- 去向：一把密钥落成几个渠道任务（密钥数 / 渠道明细） -->
      <el-table-column :label="$t('nasub.keysAdmin.colWhere')" min-width="110" align="center">
        <template #default="{ row }">
          <div class="where-cell">
            <span>{{ row.keyCount }} {{ $t('nasub.keysAdmin.whereKeys') }}</span>
            <span class="muted sub-line">{{ row.tasks }} {{ $t('nasub.keysAdmin.whereChannels') }}</span>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.keysPortal.pushModels')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">{{ row.pushModels?.join(', ') || '—' }}</template>
      </el-table-column>
      <!-- 渠道消耗：名下渠道消耗的汇总（日志口径，与结算账单同源——60
           秒同步一轮，按站点折美元合计；聚批渠道的用量在日志里按渠道归
           属，不按行重复累计；日志保留 30 天，口径即近 30 天） -->
      <el-table-column :label="$t('nasub.uploadKeys.colChannelUsed')" prop="channelUsedUsd" min-width="120">
        <template #default="{ row }">
          <span class="usage-cell">${{ money(row.channelUsedUsd) }}</span>
        </template>
      </el-table-column>
      <!-- 时间：批次最后更新（密钥行与渠道子表行取大——推进/停启/换钥都算） -->
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" min-width="165">
        <template #default="{ row }">
          <DateCell :value="row.updatedAt ? row.updatedAt * 1000 : null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>

      <!-- 推进情况：待推 / 已建成 / 失败 三计数一枚单元格（现查现算） -->
      <el-table-column :label="$t('nasub.keysAdmin.colSituation')" min-width="170">
        <template #default="{ row }">
          <span class="situation-cell">
            <el-tag :type="row.pending > 0 ? 'warning' : 'info'" size="small" effect="plain">
              {{ $t('nasub.uploadKeys.colPending') }} {{ row.pending }}
            </el-tag>
            <el-tag :type="row.created > 0 ? 'success' : 'info'" size="small" effect="plain">
              {{ $t('nasub.uploadKeys.colCreated') }} {{ row.created }}
            </el-tag>
            <el-tag :type="row.failed > 0 ? 'danger' : 'info'" size="small" effect="plain">
              {{ $t('nasub.uploadKeys.colFailed') }} {{ row.failed }}
            </el-tag>
          </span>
        </template>
      </el-table-column>

      <el-table-column :label="$t('nasub.uploadKeys.colStatus2')" prop="status" width="90">
        <template #default="{ row }">
          <el-switch v-permisaction="['nasub:adminkeys:status']" :model-value="row.status === 1" :loading="pendingRows.has(row.submitId)" :disabled="pendingRows.has(row.submitId)" @change="toggleStatus(row)" />
        </template>
      </el-table-column>

      <template #actions="{ row }">
        <el-button link type="primary" @click="openChannels(row)">{{ $t('nasub.keysAdmin.manage') }}</el-button>
        <el-button link type="primary" :disabled="testPending.has(row.submitId)" @click="openTest(row)">
          {{ $t('nasub.modelTest.open') }}
        </el-button>
      </template>

      <template #empty>
        <div class="muted">{{ $t('nasub.uploadKeys.listEmpty') }}</div>
      </template>
    </ProTable>

    <!-- 渠道明细弹窗（操作列「渠道管理」打开）：单面渠道清单，行级启停
         下发各站点（聚批摘钥/接回、独占渠道级），端点与渠道管理同款；
         权限沿用后台密钥管理的停启按钮位 -->
    <SupplierKeysChannelsDialog v-model:visible="channels.visible" :submit-id="channels.submitId" :label="channels.label" />
    <ChannelModelTestDialog v-model:visible="testVisible" :title="testTitle" :models="testModels" :run="runTest" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import ChannelModelTestDialog from '@/components/nasub/ChannelModelTestDialog.vue'
import type { ModelTestOutcome } from '@/components/nasub/ChannelModelTestDialog.vue'
import DateCell from '@/components/DateCell/index.vue'
import SupplierKeysChannelsDialog from '@/components/nasub/SupplierKeysChannelsDialog.vue'
import { money } from '@/utils/format'
import { useTable } from '@/composables'
import {
  listChannelTypes, listAdminSupplyKeys, listAdminKeyChannels, setAdminKeyStatus, testAdminKeyChannel,
  type ChannelTypeItem, type AdminSupplyKeyItem
} from '@/api/nasub'

/**
 * 后台「供应商管理」弹窗专用的密钥面板：看指定供应商名下全家的提交（含
 * 子供应商，include-children 固定开）。清单与运维口径和后台密钥管理页同
 * 款——四条件筛选（标签/分类/状态/时间，状态默认启用）、八列清单（标签
 * 只作展示）、操作列「渠道管理」开渠道明细弹窗 + 独立状态列整批停启，操作列提供测试连接；归属人
 * 筛选退场（可见集已锁定本家，清单里混着子供应商的提交）。与本目录其他
 * 密钥面板各有一套同款清单与明细弹窗，互不复用——本面板始终 owner 限定
 * （弹窗按行唤起），没有全量视角分支。
 */
defineOptions({ name: 'NaSubSupplierKeysPanel' })
const props = defineProps<{ ownerId: number }>()

const { t } = useI18n()
const pendingRows = ref(new Set<string>())
async function toggleStatus(row: AdminSupplyKeyItem) {
  if (pendingRows.value.has(row.submitId)) return
  const enabled = row.status !== 1
  pendingRows.value.add(row.submitId)
  try {
    const results = await Promise.all((row.keyIds ?? []).map(id => setAdminKeyStatus(id, enabled)))
    if (results.every(r => r.data?.synced)) {
      ElMessage.success(t(enabled ? 'nasub.uploadKeys.enableSynced' : 'nasub.uploadKeys.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.syncPending', { msg: results.find(r => r.data?.message)?.data.message || '—' }))
    }
  } catch { /* Request interceptor reports errors. */ } finally {
    try { await table.getList() } finally { pendingRows.value.delete(row.submitId) }
  }
}

// 分类过滤选项与展示名（与工作台上传同源）：目录拉不到时退回原值
const types = ref<ChannelTypeItem[]>([])
onMounted(async() => {
  try {
    const res = await listChannelTypes()
    types.value = (res.data ?? []).filter(item => item.enabled)
  } catch { /* 拦截器已上报 */ }
})
const typeName = (value: string) => types.value.find(t => t.value === value)?.name ?? value

// ---- 名下全家提交清单（范围固定本家：清单里混着子供应商的提交） ----
const table = useTable<AdminSupplyKeyItem, {
  label?: string; channelType?: string; status: number
  /** [起, 止] unix 秒字符串（value-format X）；空 = 不限 */
  timeRange?: [string, string] | null
}>({
  api: q => listAdminSupplyKeys({
    label: q.label || undefined, channelType: q.channelType || undefined,
    ownerId: props.ownerId, includeChildren: true,
    status: q.status || undefined,
    start: q.timeRange?.[0] ? Number(q.timeRange[0]) : undefined,
    end: q.timeRange?.[1] ? Number(q.timeRange[1]) : undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  // 状态默认「启用」：与后台密钥管理页同口径，先进来看活着的批次；全部切 0
  defaultQuery: () => ({ label: undefined, channelType: undefined, status: 1, timeRange: undefined })
})

// ---- 渠道明细弹窗（操作列「渠道管理」打开；行级启停与行级测试在弹窗里） ----
const channels = reactive({ visible: false, submitId: '', label: '' })

function openChannels(row: AdminSupplyKeyItem) {
  channels.submitId = row.submitId
  channels.label = row.label
  channels.visible = true
}
const testVisible = ref(false)
const testTitle = ref('')
const testModels = ref<string[]>([])
const testTargets = ref<{ id: number; label: string }[]>([])
const testPending = ref(new Set<string>())

async function openTest(row: AdminSupplyKeyItem) {
  if (testPending.value.has(row.submitId)) return
  testPending.value.add(row.submitId)
  try {
    const res = await listAdminKeyChannels(row.submitId, { state: 'created', pageIndex: 1, pageSize: 200 })
    const rows = res.data.list
    if (!rows.length) {
      ElMessage.warning(t('nasub.modelTest.noneCreated'))
      return
    }
    // 目标名 = 站点名；同站多行（逐钥渠道）补脱敏钥分辨
    const seen = new Set<string>()
    const dupSites = new Set<string>()
    for (const r of rows) {
      if (seen.has(r.siteName)) dupSites.add(r.siteName)
      seen.add(r.siteName)
    }
    testTargets.value = rows.map(r => ({
      id: r.id,
      label: dupSites.has(r.siteName) && r.keyMasked ? `${r.siteName}（${r.keyMasked}）` : r.siteName
    }))
    const models = new Set<string>()
    for (const r of rows) for (const m of r.modelNames ?? []) models.add(m)
    if (!models.size) {
      ElMessage.warning(t('nasub.modelTest.noModels'))
      return
    }
    testModels.value = Array.from(models)
    testTitle.value = t('nasub.modelTest.title', { label: row.label })
    testVisible.value = true
  } catch { /* Request interceptor reports errors. */ } finally {
    testPending.value.delete(row.submitId)
  }
}

/** 弹窗的执行回调：一个模型在全部建成渠道上顺序测，逐目标回结果。 */
async function runTest(model: string): Promise<ModelTestOutcome[]> {
  const multi = testTargets.value.length > 1
  const outcomes: ModelTestOutcome[] = []
  for (const tg of testTargets.value) {
    try {
      const r = (await testAdminKeyChannel(tg.id, model)).data
      outcomes.push({ label: multi ? tg.label : undefined, ok: !!r?.ok, msg: r?.msg || '', seconds: r?.seconds || 0 })
    } catch(e) {
      // 拦截器已弹错；行上落一条失败结果（多目标继续测下一站）
      outcomes.push({
        label: multi ? tg.label : undefined, ok: false,
        msg: (e as Error)?.message || t('nasub.modelTest.requestFailed'), seconds: 0
      })
    }
  }
  return outcomes
}
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.label-cell { font-family: var(--el-font-family-mono, monospace); }

// 去向：密钥数一行、渠道数一行——两枚数字不挤在一格里
.where-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.4;

  .sub-line { font-size: 12px; }
}

// 推进情况：三枚计数横排，零值灰显不抢眼
.situation-cell {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
}

.usage-cell { font-family: var(--el-font-family-mono, monospace); }

</style>
