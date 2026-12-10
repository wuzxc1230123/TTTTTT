<template>
  <div class="keys-portal-panel">
    <!-- 说明条：本人及名下子供应商的提交 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.keysPortal.hint') }}</el-alert>

    <!-- 我的提交：一行一次提交，推进计数现查现算 -->
    <div class="list-head">
      <h3 class="list-title">{{ $t('nasub.keysPortal.listTitle') }}</h3>
      <el-button link type="primary" @click="table.getList()">{{ $t('nasub.uploadKeys.refresh') }}</el-button>
    </div>
    <ProTable :table="table" row-key="submitId" panels>
      <template #search>
        <!-- 供应商/标签走文本框（回车或搜索按钮即查，清空即查；后端
             ownerName/label 都是家族内模糊），供应商项仍按家族人数显隐
             （只有自己时没有可筛的提交人）；分类下拉候选=全量目录（见
             script），状态三选项默认启用，时间范围可空 -->
        <el-form-item v-if="family.length > 1" :label="$t('nasub.keysPortal.supplier')">
          <el-input
            v-model="table.query.supplier"
            clearable
            :placeholder="$t('nasub.keysPortal.supplierPh')"
            @clear="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.label')">
          <el-input
            v-model="table.query.label"
            clearable
            :placeholder="$t('nasub.keysPortal.labelPh')"
            @clear="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.uploadKeys.category')">
          <el-select
            v-model="table.query.channelType"
            clearable
            filterable
            :placeholder="$t('nasub.keysPortal.statusAll')"
            @change="table.search()"
          >
            <el-option v-for="t in types" :key="t.value" :label="t.name" :value="t.value" />
          </el-select>
        </el-form-item>
        <!-- 状态与行上开关同一聚合口径：批内任一密钥停用即整批算停用；五
             个密钥/渠道面统一「全部/启用/停用」三选项、默认启用（0 = 全
             部，后端 omitempty 不下发） -->
        <el-form-item :label="$t('nasub.uploadKeys.colStatus2')">
          <el-select v-model="table.query.status" @change="table.search()">
            <el-option :label="$t('nasub.keysPortal.statusAll')" :value="0" />
            <el-option :label="$t('nasub.keysPortal.statusEnabled')" :value="1" />
            <el-option :label="$t('nasub.keysPortal.statusDisabled')" :value="2" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.requestLogs.time')" class="is-wide">
          <el-date-picker
            v-model="rangeModel"
            type="datetimerange"
            value-format="X"
            clearable
            @change="table.search()"
          />
        </el-form-item>
      </template>

      <el-table-column :label="$t('nasub.keysPortal.supplier')" prop="ownerName" min-width="150" show-overflow-tooltip />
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
        <template #default="{ row }">
          <DateCell :value="(row.updatedAt || row.createdAt) * 1000 || null" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.uploadKeys.colStatus2')" prop="status" width="90">
        <template #default="{ row }">
          <el-switch :model-value="row.status === 1" :loading="pendingRows.has(row.submitId)" :disabled="pendingRows.has(row.submitId)" @change="toggleStatus(row)" />
        </template>
      </el-table-column>
      <!-- 操作：测试连接——按提交拉建成渠道，弹窗里逐模型跑真实调用 -->
      <el-table-column :label="$t('common.actions')" width="100" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" :disabled="testPending.has(row.submitId)" @click="openTest(row)">
            {{ $t('nasub.modelTest.open') }}
          </el-button>
        </template>
      </el-table-column>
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
  listChannelTypeCatalog, listKeyChannels, listPortalFamily, listSupplyKeys,
  setKeyStatus, testKeyChannel, type ChannelTypeCatalogItem, type FamilyMember, type SupplyKeyItem
} from '@/api/nasub'

/**
 * 工作台「密钥管理」页专用：查看自己及名下子供应商的提交。运维有整批停
 * 启开关 + 操作列「测试连接」：按提交拉建成渠道行，弹窗里逐模型跑 new-api
 * 的渠道测试（真实模型调用）。与本目录其他密钥面板各有一套同款清单，互
 * 不复用；测试弹窗是共用组件（ChannelModelTestDialog）。
 */
defineOptions({ name: 'NaSubPortalKeysPanel' })
const { t } = useI18n()

const table = useTable<SupplyKeyItem, { label?: string; channelType?: string; supplier?: string; status?: number; start?: number; end?: number }>({
  api: q => listSupplyKeys({
    family: true, ownerName: q.supplier?.trim() || undefined,
    timeDesc: true,
    label: q.label || undefined, channelType: q.channelType || undefined,
    status: q.status || undefined,
    start: q.start, end: q.end,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'submitId',
  defaultQuery: () => ({ label: undefined, channelType: undefined, supplier: undefined, status: 1, start: undefined, end: undefined })
})

// 时间范围进 query（start/end unix 秒）：走 computed 双向绑定，ProTable 的
// 重置把 query 恢复默认时选择框跟着清空
const rangeModel = computed<[number, number] | null>({
  // getter 显式断言元组：query.start/end 的真值收窄不出 [number, number]，
  // 泛型重载失配会把 setter 参数拖成隐式 any（vue-tsc TS2769/TS7006）
  get: () => (table.query.start && table.query.end
    ? [table.query.start, table.query.end] as [number, number]
    : null),
  set: v => {
    table.query.start = v?.[0]
    table.query.end = v?.[1]
  }
})

// ---- 筛选候选 ----
// 供应商/标签是文本框（后端 ownerName/label 家族内模糊），无候选；供应商
// 项显隐看家族人数（只有自己时没有可筛的提交人）。分类下拉=全量目录
// （/channel-type-options，启用停用都出——筛的是历史提交，分类退场也要
// 能筛；不是上传页那张上号白名单）。候选加载失败不拦筛选——下拉空着也
// 能手按搜索。
const family = ref<FamilyMember[]>([])
const types = ref<ChannelTypeCatalogItem[]>([])
onMounted(async() => {
  try {
    types.value = (await listChannelTypeCatalog()).data ?? []
  } catch { /* Request interceptor reports errors. */ }
  try {
    family.value = (await listPortalFamily()).data ?? []
  } catch { /* Request interceptor reports errors. */ }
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
.hint { margin-bottom: 12px; }
.list-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.list-title { margin: 0; font-size: 15px; }
.label-cell { font-family: monospace; }
</style>
