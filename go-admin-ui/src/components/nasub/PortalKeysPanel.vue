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
      <!-- 操作：测试连接——探针式弹窗：自动开窗测试、渐进显示结果 -->
      <el-table-column :label="$t('common.actions')" width="100" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" @click="openTest(row)">
            {{ $t('nasub.modelTest.open') }}
          </el-button>
        </template>
      </el-table-column>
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
  listChannelTypeCatalog, listPortalFamily, listSupplyKeys,
  setKeyStatus, startKeySubmitTest, pollKeySubmitTest,
  type ChannelTypeCatalogItem, type FamilyMember, type SupplyKeyItem
} from '@/api/nasub'

/**
 * 工作台「密钥管理」页专用：查看自己及名下子供应商的提交。运维有整批停
 * 启开关 + 操作列「测试连接」：站点管理页探针同款交互——点按钮立即开窗，
 * 后台挑该提交已建成渠道里冻结名单最多的一行直测一次（站点自选模型），
 * 弹窗里「测试中」渐进落成败与站点理由。与本目录其他密钥面板各有一套同
 * 款清单，互不复用。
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
.hint { margin-bottom: 12px; }
.list-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.list-title { margin: 0; font-size: 15px; }
.label-cell { font-family: monospace; }
.test-result-body { display: flex; align-items: center; justify-content: center; min-height: 56px; padding: 12px 0; }
.test-fail-msg { color: var(--el-color-danger); line-height: 1.6; }
</style>
