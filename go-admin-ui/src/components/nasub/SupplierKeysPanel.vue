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
        <el-button link type="primary" @click="openTest(row)">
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
import { onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import SupplierKeysChannelsDialog from '@/components/nasub/SupplierKeysChannelsDialog.vue'
import { money } from '@/utils/format'
import { useTable } from '@/composables'
import {
  listChannelTypes, listAdminSupplyKeys, setAdminKeyStatus,
  startAdminSubmitTest, pollAdminSubmitTest, type ChannelTypeItem, type AdminSupplyKeyItem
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

function openTest(row: AdminSupplyKeyItem) {
  startAdminSubmitTest(row.submitId).then(res => {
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
        const r = await pollAdminSubmitTest(row.submitId, res.data.testId)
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

// 测试连接弹窗：结果居中一行，错误信息红显
.test-result-body {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 56px;
  padding: 12px 0;
}

.test-fail-msg { color: var(--el-color-danger); line-height: 1.6; }

</style>
