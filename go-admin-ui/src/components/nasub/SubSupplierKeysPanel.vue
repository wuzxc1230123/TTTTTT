<template>
  <div class="keys-sub-supplier-panel">
    <!-- 指定子供应商一人的提交清单：无家族口径（不供应商筛选、不归属列），
         弹窗形态走扁平表格 -->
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
        <!-- 状态与行上开关同一聚合口径：批内任一密钥停用即整批算停用；五
             个密钥/渠道面统一「全部/启用/停用」、默认启用（0 = 全部，后端
             omitempty 不下发） -->
        <el-form-item :label="$t('nasub.uploadKeys.colStatus2')">
          <el-select v-model="table.query.status" @change="table.search()">
            <el-option :label="$t('nasub.keysPortal.statusAll')" :value="0" />
            <el-option :label="$t('nasub.keysPortal.statusEnabled')" :value="1" />
            <el-option :label="$t('nasub.keysPortal.statusDisabled')" :value="2" />
          </el-select>
        </el-form-item>
        <!-- 时间范围可空（密钥无保留期）：start/end 落批次最后更新时间，
             与时间列同源 -->
        <el-form-item :label="$t('nasub.requestLogs.time')">
          <el-date-picker
            v-model="rangeModel"
            type="datetimerange"
            value-format="X"
            clearable
            @change="table.search()"
          />
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.uploadKeys.colLabel')" prop="label" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <span class="label-cell">{{ row.label }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colType')" prop="channelType" min-width="120" />
      <el-table-column :label="$t('nasub.keysPortal.pushModels')" min-width="200" show-overflow-tooltip>
        <template #default="{ row }">{{ row.pushModels?.join(', ') || '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colChannelUsed')" prop="channelUsedUsd" min-width="120">
        <template #default="{ row }">${{ money(row.channelUsedUsd) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colTime')" prop="updatedAt" min-width="160">
        <template #default="{ row }"><DateCell :value="(row.updatedAt || row.createdAt) * 1000 || null" /></template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colStatus2')" prop="status" width="90">
        <template #default="{ row }">
          <el-switch :model-value="row.status === 1" :loading="pendingRows.has(row.submitId)" :disabled="pendingRows.has(row.submitId)" @change="toggleStatus(row)" />
        </template>
      </el-table-column>
      <!-- 操作：测试连接——按提交拉建成渠道，弹窗里逐模型跑真实调用 -->
      <template #actions="{ row }">
        <el-button link type="primary" :disabled="testPending.has(row.submitId)" @click="openTest(row)">
          {{ $t('nasub.modelTest.open') }}
        </el-button>
      </template>
    </ProTable>
    <ChannelModelTestDialog v-model:visible="testVisible" :title="testTitle" :models="testModels" :run="runTest" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import ChannelModelTestDialog from '@/components/nasub/ChannelModelTestDialog.vue'
import type { ModelTestOutcome } from '@/components/nasub/ChannelModelTestDialog.vue'
import { useTable } from '@/composables'
import { money } from '@/utils/format'
import {
  listKeyChannels, listSupplyKeyOptions, listSupplyKeys,
  setKeyStatus, testKeyChannel, type SupplyKeyItem, type SupplyKeyUploadOption
} from '@/api/nasub'

/**
 * 子供应商「密钥管理」弹窗专用（工作台·子供应商页）：只看指定子供应商
 * 一人的提交清单，可见集由后端按 owner 收敛。与工作台「密钥管理」页
 * （PortalKeysPanel，家族清单）口径不同，拆开独立互不牵连；操作列同款
 * 「测试连接」，测试弹窗是共用组件（ChannelModelTestDialog）。
 */
defineOptions({ name: 'NaSubSubSupplierKeysPanel' })
const props = defineProps<{ supplierId: number }>()
const { t } = useI18n()
const types = ref<SupplyKeyUploadOption[]>([])
onMounted(async() => {
  try {
    types.value = (await listSupplyKeyOptions()).data ?? []
  } catch { /* Request interceptor reports errors. */ }
})
const table = useTable<SupplyKeyItem, { label?: string; channelType?: string; status?: number; start?: number; end?: number }>({
  api: q => listSupplyKeys({
    label: q.label || undefined, channelType: q.channelType || undefined,
    status: q.status || undefined,
    start: q.start, end: q.end,
    owner: props.supplierId, family: true, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  defaultQuery: () => ({ label: undefined, channelType: undefined, status: 1, start: undefined, end: undefined })
})

// 时间范围进 query（start/end unix 秒）：走 computed 双向绑定，ProTable
// 的重置把 query 恢复默认时选择框跟着清空
const rangeModel = computed<[number, number] | null>({
  get: (): [number, number] | null =>
    table.query.start != null && table.query.end != null ? [table.query.start, table.query.end] : null,
  set: (v: [number, number] | null) => {
    table.query.start = v?.[0]
    table.query.end = v?.[1]
  }
})
const pendingRows = ref(new Set<string>())
async function toggleStatus(row: SupplyKeyItem) {
  if (pendingRows.value.has(row.submitId)) return
  const enabled = row.status !== 1
  pendingRows.value.add(row.submitId)
  try {
    const results = await Promise.all((row.keyIds ?? []).map(id => setKeyStatus(id, enabled)))
    if (results.every(r => r.data?.synced)) {
      ElMessage.success(t(enabled ? 'nasub.uploadKeys.enableSynced' : 'nasub.uploadKeys.disableSynced'))
    } else {
      ElMessage.warning(t('nasub.uploadKeys.syncPending', { msg: results.find(r => r.data?.message)?.data.message || '—' }))
    }
  } catch { /* Refresh reconciles partially completed batch updates. */ } finally {
    try { await table.getList() } finally { pendingRows.value.delete(row.submitId) }
  }
}

// ---- 测试连接：按提交拉建成渠道行 → 冻结名单并集进弹窗，逐模型跑真实
// 调用（渠道测试端点按渠道行 × 模型，多渠道提交逐目标顺序测） ----
const testVisible = ref(false)
const testTitle = ref('')
const testModels = ref<string[]>([])
const testTargets = ref<{ id: number; label: string }[]>([])
const testPending = ref(new Set<string>())

async function openTest(row: SupplyKeyItem) {
  if (testPending.value.has(row.submitId)) return
  testPending.value.add(row.submitId)
  try {
    const res = await listKeyChannels(row.submitId, { state: 'created', pageIndex: 1, pageSize: 200 })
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
      const r = (await testKeyChannel(tg.id, model)).data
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

<style scoped>
.label-cell { font-family: monospace; }
</style>
