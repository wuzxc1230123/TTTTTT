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
      <!-- 操作：测试连接——探针式弹窗：自动开窗测试、渐进显示结果 -->
      <template #actions="{ row }">
        <el-button link type="primary" @click="openTest(row)">
          {{ $t('nasub.modelTest.open') }}
        </el-button>
      </template>
    </ProTable>

    <!-- 测试连接弹窗：点按钮立即开窗，先亮「测试中」，done 直接落结果——
         正常，或错误信息（站点原话，红字）。关窗即停轮询（任务后台继续，
         再点复用在途任务号续看，双击不叠加真实调用） -->
    <el-dialog v-model="test.visible" :title="test.title" width="480px" append-to-body :close-on-click-modal="false" class="ga-dlg ga-dlg--xs">
      <div class="test-result-body">
        <el-tag v-if="!test.done" type="primary" effect="plain">{{ $t('nasub.modelTest.running') }}</el-tag>
        <el-tag v-else-if="test.ok" type="success" size="large">{{ $t('nasub.modelTest.ok') }}</el-tag>
        <div v-else class="test-fail-msg">{{ test.msg || '—' }}</div>
      </div>
      <template #footer>
        <el-button @click="test.visible = false">{{ $t('nasub.modelTest.close') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import { useTable } from '@/composables'
import { money } from '@/utils/format'
import {
  listSupplyKeyOptions, listSupplyKeys,
  setKeyStatus, startKeySubmitTest, pollKeySubmitTest, type SupplyKeyItem, type SupplyKeyUploadOption
} from '@/api/nasub'

/**
 * 子供应商「密钥管理」弹窗专用（工作台·子供应商页）：只看指定子供应商
 * 一人的提交清单，可见集由后端按 owner 收敛。与工作台「密钥管理」页
 * （PortalKeysPanel，家族清单）口径不同，拆开独立互不牵连；操作列同款
 * 「测试连接」：站点管理页探针同款交互——自动开窗，后台直测（挑名单最
 * 多的建成渠道测一次），成败渐进落弹窗。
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

// ---- 测试连接：不弹窗——后台挑该提交已建成渠道里冻结模型名单最多的一
// 行直测一次（站点自选模型），按钮转圈轮询，跑完一条通知说成败（失败是
// ---- 测试连接（站点管理页探针同款交互）：点按钮立即开窗——后台挑该提
// 交已建成渠道里冻结名单最多的一行直测一次（站点自选模型），目标行先亮
// 「测试中」骨架，1s 轮询渐进落成败/耗时/站点理由；关窗即停轮询（任务
// 后台继续，再点复用在途任务号续看，双击不叠加真实调用；单次调用最坏
// 120s，所以走 start/status 两段式） ----
const test = reactive({
  visible: false, title: '', target: '', done: false, ok: false, msg: '', seconds: 0
})
let testTimer: ReturnType<typeof setInterval> | null = null

function stopTestPolling() {
  if (testTimer) {
    clearInterval(testTimer)
    testTimer = null
  }
}
watch(() => test.visible, visible => {
  if (!visible) stopTestPolling()
})
onBeforeUnmount(stopTestPolling)

function openTest(row: SupplyKeyItem) {
  startKeySubmitTest(row.submitId).then(res => {
    test.title = t('nasub.modelTest.title', { label: row.label })
    test.target = res.data.target
    test.done = false
    test.ok = false
    test.msg = ''
    test.seconds = 0
    test.visible = true
    stopTestPolling()
    testTimer = setInterval(async() => {
      if (!test.visible || test.done) return stopTestPolling()
      try {
        const r = await pollKeySubmitTest(row.submitId, res.data.testId)
        test.ok = !!r.data?.ok
        test.msg = r.data?.msg || ''
        test.seconds = r.data?.seconds || 0
        if (r.data?.done) {
          test.done = true
          stopTestPolling()
        }
      } catch {
        // 任务过期等业务错：拦截器已报错文案，停轮询留当前快照
        stopTestPolling()
        test.done = true
      }
    }, 1000)
  }).catch(() => {
    // Request interceptor reports errors.
  })
}
</script>

<style scoped>
.label-cell { font-family: monospace; }
.test-result-body { display: flex; align-items: center; justify-content: center; min-height: 56px; padding: 12px 0; }
.test-fail-msg { color: var(--el-color-danger); line-height: 1.6; }
</style>
