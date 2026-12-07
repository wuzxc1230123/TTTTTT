<template>
  <div class="proxy-pool-panel">
    <!-- 说明条：心跳节奏 + 判死/删除自动换渠道 + 支持的协议 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.proxyPool.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 池子：一行一条代理；状态/延迟/失败计数由后台心跳写，这里展示。
             布局与站点页（pools）同构：搜索面板 + 工具栏走 ProTable 插槽。 -->
        <ProTable :table="table" row-key="id" selection :actions-width="90">
          <template #search>
            <el-form-item :label="$t('nasub.proxyPool.searchLabel')">
              <el-input v-model="table.query.label" clearable :placeholder="$t('nasub.proxyPool.labelPh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.proxyPool.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.proxyPool.statusAll')">
                <el-option :label="$t('nasub.proxyPool.statusAlive')" value="alive" />
                <el-option :label="$t('nasub.proxyPool.statusDead')" value="dead" />
                <el-option :label="$t('nasub.proxyPool.statusUnknown')" value="unknown" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.proxyPool.addTitle') }}</el-button>
            <el-button
              type="warning"
              plain
              :disabled="table.multiple"
              @click="batchDelete"
            >{{ $t('nasub.proxyPool.batchDelete') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.proxyPool.colLabel')" prop="label" min-width="110" show-overflow-tooltip>
            <template #default="{ row }">{{ row.label || '—' }}</template>
          </el-table-column>
          <!-- 地址：协议打头（tag），凭据不回显，只标「带凭据」 -->
          <el-table-column :label="$t('nasub.proxyPool.colAddress')" min-width="230">
            <template #default="{ row }">
              <div class="addr">
                <el-tag size="small" :type="schemeTag(row.scheme)" disable-transitions class="scheme-tag">{{ row.scheme }}</el-tag>
                <span class="mono">{{ row.host }}</span>
                <el-tag v-if="row.hasAuth" size="small" type="info" disable-transitions class="auth-tag">
                  {{ $t('nasub.proxyPool.hasAuth') }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.proxyPool.colStatus')" width="100">
            <template #default="{ row }">
              <el-tag v-if="row.status === 1" type="success" disable-transitions>{{ $t('nasub.proxyPool.statusAlive') }}</el-tag>
              <el-tag v-else-if="row.status === 2" type="danger" disable-transitions>{{ $t('nasub.proxyPool.statusDead') }}</el-tag>
              <el-tag v-else type="info" disable-transitions>{{ $t('nasub.proxyPool.statusUnknown') }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.proxyPool.colLatency')" width="90">
            <template #default="{ row }">
              <span v-if="row.status === 1">{{ row.latencyMs }} ms</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.proxyPool.colFailCount')" width="100">
            <template #default="{ row }">
              <span :class="{ dead: row.failCount > 0 }">{{ row.failCount || 0 }}</span>
            </template>
          </el-table-column>
          <!-- 最后检测：不可用时悬停看失败原因（心跳写的 last_error） -->
          <el-table-column :label="$t('nasub.proxyPool.colLastCheck')" min-width="160">
            <template #default="{ row }">
              <el-tooltip v-if="row.status === 2 && row.lastError" :content="row.lastError" placement="top">
                <span class="mono check-time">{{ formatTime(row.lastCheckAt) }}</span>
              </el-tooltip>
              <span v-else-if="row.lastCheckAt">{{ formatTime(row.lastCheckAt) }}</span>
              <span v-else class="muted">{{ $t('nasub.proxyPool.neverChecked') }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.proxyPool.colCreatedAt')" min-width="160">
            <template #default="{ row }">{{ formatTime(row.createdAt) }}</template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="danger" @click="removeRow(row)">{{ $t('common.delete') }}</el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.proxyPool.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 批量入库弹窗：备注单独一个输入框（对整批生效），地址多行逐行解析，
         非法行提交前拦下；入库结果（跳过明细）留在弹窗里，便于修掉剩下
         的行再提交 -->
    <el-dialog
      v-model="add.visible"
      :title="$t('nasub.proxyPool.addTitle')"
      width="640px"
      top="6vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form label-width="auto">
        <el-form-item :label="$t('nasub.proxyPool.colLabel')">
          <el-input
            v-model="add.label"
            clearable
            :maxlength="40"
            :placeholder="$t('nasub.proxyPool.addLabelPh')"
          />
          <div class="form-hint">{{ $t('nasub.proxyPool.addLabelHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.proxyPool.colAddress')">
          <el-input
            v-model="add.lines"
            type="textarea"
            :rows="8"
            class="mono"
            :placeholder="$t('nasub.proxyPool.addLinesPh')"
          />
          <div class="form-hint">{{ $t('nasub.proxyPool.addLinesHint') }}</div>
        </el-form-item>
      </el-form>
      <el-alert v-if="add.result" :type="add.result.skipped.length ? 'warning' : 'success'" :closable="false" class="hint">
        <div>{{ $t('nasub.proxyPool.addOk', { n: add.result.added }) }}</div>
        <div v-for="(s, i) in add.result.skipped" :key="i" class="skip-line">{{ s.url }} — {{ s.reason }}</div>
      </el-alert>
      <template #footer>
        <el-button @click="add.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submitAdd">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { useVisiblePolling } from '@/composables/useVisiblePolling'
import { fmtMinute } from '@/utils/format'
import {
  listProxyPool, addProxyPool, deleteProxyPool, type ProxyPoolItem, type ProxyPoolAddItem, type ProxyPoolAddResult
} from '@/api/nasub'

/**
 * 代理池管理面板（/nasub/admin/proxy-pool，供货管理目录下）：出口代理的
 * 集中管理——批量入库（备注单独一个输入框 + 多行地址）、删除（单行/勾
 * 选批量）；状态由后台心跳（worker 定时探测，默认 5 分钟一轮、64 路并发）
 * 维护，页面只读展示，30s 轻轮询跟上心跳节奏。支持 http/https/socks5/
 * socks5h；代理判死或删除时，引用它的渠道由服务端自动迁到池内可用代理，
 * 删除时池内没有可用代理则改为直连（响应回迁移 / 清空条数）。
 */
defineOptions({ name: 'NaSubProxyPoolPanel' })

const { t } = useI18n()

const formatTime = (sec?: number) => (sec ? fmtMinute(sec * 1000) : '—')

// 协议 tag 配色：socks 系一色、http 系一色，扫一眼能分出池子构成
const schemeTag = (scheme: string) => (scheme === 'http' || scheme === 'https' ? 'success' : 'primary')

const table = useTable<ProxyPoolItem, { label?: string; status?: string }>({
  api: async q => {
    const res = await listProxyPool({
      label: q.label, status: q.status, pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ label: undefined, status: undefined })
})

function refresh() {
  void table.getList()
}

// ---- 30s 轻轮询：跟上心跳的状态翻转。页面隐藏（后台标签页）、或页面在
// keep-alive 缓存里（人已切到别的页）时不轮询，回来先补一拍 ----
useVisiblePolling(30_000, refresh)

// ---- 批量入库：备注一个输入框（整批复用）+ 地址多行逐行解析 ----
const add = reactive<{ visible: boolean; label: string; lines: string; result: ProxyPoolAddResult | null }>({
  visible: false, label: '', lines: '', result: null
})
const saving = ref(false)

// 行格式：纯地址，须 http(s):// 或 socks5(h)://（备注已独立成输入框）
const LINE_RE = /^(?:https?|socks5h?):\/\/\S+$/i

function openAdd() {
  add.label = ''
  add.lines = ''
  add.result = null
  add.visible = true
}

/** 逐行解析：返回可提交项与非法行号（1 起，空行跳过不占错误）。 */
function parseLines(): { items: ProxyPoolAddItem[]; bad: number[] } {
  const items: ProxyPoolAddItem[] = []
  const bad: number[] = []
  const label = add.label.trim()
  add.lines.split('\n').forEach((raw, idx) => {
    const line = raw.trim()
    if (!line) return
    if (!LINE_RE.test(line)) {
      bad.push(idx + 1)
      return
    }
    items.push(label ? { label, url: line } : { url: line })
  })
  return { items, bad }
}

const submitAdd = () => {
  const { items, bad } = parseLines()
  if (bad.length) {
    ElMessage.error(t('nasub.proxyPool.badLines', { lines: bad.join('、') }))
    return
  }
  if (items.length === 0) {
    ElMessage.error(t('nasub.proxyPool.noLines'))
    return
  }
  void saveAdd(items)
}

async function saveAdd(items: ProxyPoolAddItem[]) {
  saving.value = true
  try {
    const res = await addProxyPool(items)
    add.result = res.data
    ElMessage.success(t('nasub.proxyPool.addOk', { n: res.data.added }))
    await table.getList()
  } finally {
    saving.value = false
  }
}

// ---- 删除（单行 / 勾选批量）：先确认再删；服务端把引用渠道迁到池内可
// 用代理（删除即更换，与心跳判死同一机制），池内没有可用代理时改为直连
// （代理清空），响应回迁移 / 清空条数，有迁移或清空时按条数提示 ----

function notifyDelete(n: number, migrated: number, cleared: number) {
  if (migrated > 0 && cleared > 0) {
    ElMessage.success(t('nasub.proxyPool.deleteOkMixed', { n, m: migrated, c: cleared }))
  } else if (migrated > 0) {
    ElMessage.success(t('nasub.proxyPool.deleteOkMigrated', { n, m: migrated }))
  } else if (cleared > 0) {
    ElMessage.success(t('nasub.proxyPool.deleteOkCleared', { n, c: cleared }))
  } else {
    ElMessage.success(t('nasub.proxyPool.deleteOk', { n }))
  }
}

function removeRow(row: ProxyPoolItem) {
  ElMessageBox.confirm(t('nasub.proxyPool.deleteConfirm', { host: `${row.scheme}://${row.host}` }), {
    confirmButtonText: t('common.dialogConfirm'),
    cancelButtonText: t('common.dialogCancel'),
    type: 'warning'
  }).then(async() => {
    try {
      const res = await deleteProxyPool(row.id)
      notifyDelete(1, res.data?.migrated || 0, res.data?.cleared || 0)
    } finally {
      await table.getList()
    }
  }).catch(() => {})
}

function batchDelete() {
  const ids = table.selectedIds.filter((id): id is number => typeof id === 'number')
  if (ids.length === 0) return
  ElMessageBox.confirm(t('nasub.proxyPool.batchDeleteConfirm', { n: ids.length }), {
    confirmButtonText: t('common.dialogConfirm'),
    cancelButtonText: t('common.dialogCancel'),
    type: 'warning'
  }).then(async() => {
    try {
      let migrated = 0
      let cleared = 0
      for (const id of ids) {
        const res = await deleteProxyPool(id)
        migrated += res.data?.migrated || 0
        cleared += res.data?.cleared || 0
      }
      notifyDelete(ids.length, migrated, cleared)
    } finally {
      await table.getList()
    }
  }).catch(() => {})
}

defineExpose({ refresh })
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}

.muted { color: var(--el-text-color-secondary); }

.mono {
  font-family: var(--ga-font-mono);
  font-size: 12px;
}

.addr {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 6px;
}

.scheme-tag,
.auth-tag { flex-shrink: 0; }

.check-time { cursor: help; }

.dead { color: var(--el-color-danger); }

.skip-line {
  font-size: 12px;
  font-family: var(--ga-font-mono);
  word-break: break-all;
}
</style>
