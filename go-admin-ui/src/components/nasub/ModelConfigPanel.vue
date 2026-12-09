<template>
  <div class="model-config-panel">
    <!-- 说明条：目录的作用与口径（启用的进可选名单；不做删除） -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.modelConfig.hint') }}</el-alert>

    <el-row :gutter="16">
      <!-- 左：渠道分类目录（来自渠道分类页维护的目录，接口拉取），选中值即表格查询的 channelType -->
      <el-col :span="4" :xs="24">
        <el-card shadow="never" class="type-card">
          <template #header>{{ $t('nasub.modelConfig.typeTitle') }}</template>
          <div class="type-list">
            <button
              v-for="ct in channelTypes"
              :key="ct.value"
              type="button"
              class="type-item"
              :class="{ 'is-active': ct.value === table.query.channelType }"
              @click="selectType(ct.value)"
            >
              {{ ct.name }}
            </button>
          </div>
        </el-card>
      </el-col>

      <!-- 右：该类型下的模型目录，布局与播报管理同构（ProTable 接管管道） -->
      <el-col :span="20" :xs="24">
        <ProTable :table="table" selection row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.modelConfig.searchName')">
              <el-input v-model="table.query.keyword" clearable :placeholder="$t('nasub.modelConfig.namePh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.modelConfig.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.modelConfig.statusAll')">
                <el-option :label="$t('nasub.modelConfig.statusEnabled')" value="enabled" />
                <el-option :label="$t('nasub.modelConfig.statusDisabled')" value="disabled" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.modelConfig.addTitle') }}</el-button>
            <!-- 依赖选中的批量操作：次级 plain，禁用态一眼可辨（不用填充按钮） -->
            <el-button plain :disabled="table.multiple" :loading="batchBusy" @click="batchSet(true)">
              {{ $t('nasub.modelConfig.batchEnable') }}
            </el-button>
            <el-button plain :disabled="table.multiple" :loading="batchBusy" @click="batchSet(false)">
              {{ $t('nasub.modelConfig.batchDisable') }}
            </el-button>
          </template>

          <el-table-column :label="$t('nasub.modelConfig.colName')" prop="model" min-width="220" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.model }}</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用即从可选名单撤下，启用回到名单——与播报管理同构 -->
          <el-table-column :label="$t('nasub.modelConfig.colStatus')" width="90">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>

          <template #empty>
            <div class="muted">{{ $t('nasub.modelConfig.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 批量添加弹窗：逗号分隔的模型名（中英文逗号都认）；拆分/去重在前端做，
         上限与去重口径服务端再兜一道（响应回执带 added/skipped 计数） -->
    <el-dialog
      v-model="addForm.visible"
      :title="$t('nasub.modelConfig.addTitle')"
      width="560px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form label-width="auto">
        <el-form-item :label="$t('nasub.modelConfig.colName')">
          <el-input
            v-model="addForm.text"
            type="textarea"
            :rows="8"
            :placeholder="$t('nasub.modelConfig.addPh')"
          />
          <div class="form-hint">{{ $t('nasub.modelConfig.addHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="addForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="adding" @click="submitAdd">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listModelConfigs, addModelConfigs, setModelConfigsStatus, listChannelTypes, type ChannelTypeItem,
  type ModelConfigItem
} from '@/api/nasub'

/**
 * 模型配置面板（/nasub/admin/models，配置与运维目录下）：左侧是渠道分类
 * 目录（渠道分类页维护，接口拉取），右侧维护该分类下可选的模型名单——
 * 上号等场景按启用的名单提示可选项。目录只有批量添加与启停两种写操作
 * （状态列即开关，行内启停 = 单条的批量启停，与播报管理同构），不做删除；
 * 列表按模型名升序，切分类即重查（页码回 1，关键词与状态过滤保留）。
 */
defineOptions({ name: 'NaSubModelConfigPanel' })

const { t } = useI18n()

// 分类目录（启用项，按 sort,id）：先拉目录再定默认选中——首次搜索 gating
// 在目录落地之后，defaultQuery 里的 channelType 留空等这里填
const channelTypes = ref<ChannelTypeItem[]>([])

const table = useTable<ModelConfigItem, { channelType?: string; keyword?: string; status?: string }>({
  api: q => listModelConfigs({
    channelType: q.channelType, keyword: q.keyword, status: q.status, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  immediate: false,
  // 状态筛选默认「启用」：进页面先看在名单里的模型，停用条目按需再查；
  // channelType 也在 query 里——左侧目录的选中值与它是同一份数据，重置
  // 按钮连带回到第一类，两处永远不会各说各话。
  defaultQuery: () => ({ channelType: undefined, keyword: undefined, status: 'enabled' })
})

onMounted(async() => {
  const res = await listChannelTypes()
  channelTypes.value = (res.data ?? []).filter(ct => ct.enabled)
  if (channelTypes.value.length) {
    table.query.channelType = channelTypes.value[0].value
  }
  await table.getList()
})

// ---- 切换渠道分类：页码回 1，keyword/status 保留 ----
function selectType(value: string) {
  if (table.query.channelType === value) return
  table.query.channelType = value
  void table.search()
}

// ---- 批量启停：batchSet(false) 即批量禁用 ----
const batchBusy = ref(false)

async function batchSet(enabled: boolean) {
  const ids = table.selectedIds as number[]
  if (!ids.length) {
    ElMessage.warning(t('nasub.modelConfig.emptySelection'))
    return
  }
  batchBusy.value = true
  try {
    await setModelConfigsStatus(ids, enabled)
    ElMessage.success(t(enabled ? 'nasub.modelConfig.enableOk' : 'nasub.modelConfig.disableOk'))
    await table.getList()
  } finally {
    batchBusy.value = false
  }
}

// ---- 行内启停：开关先翻（v-model），失败回滚（响应已被拦截器上报，----
//      这里只还原状态）；默认过滤「启用」，成功后重查清单——停用的行当场退场
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

async function toggleStatus(row: ModelConfigItem) {
  pendingRows.value.add(row.id)
  try {
    await setModelConfigsStatus([row.id], row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.modelConfig.enableOk' : 'nasub.modelConfig.disableOk'))
    await table.getList()
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.id)
  }
}

// ---- 批量添加：逗号分隔（中文逗号「，」一并认作分隔符）；拆分/trim/----
//      去空项/请求内去重在前端，上限服务端也兜一道。回执的 added/skipped
//      都值得报告——静默去重会让粘贴者以为全部都进来了。
const adding = ref(false)
const addForm = reactive({ visible: false, text: '' })

function openAdd() {
  addForm.text = ''
  addForm.visible = true
}

function parseNames(text: string): string[] {
  return [...new Set(text.split(/[,，]/).map(name => name.trim()).filter(Boolean))]
}

async function submitAdd() {
  const names = parseNames(addForm.text)
  if (!names.length) {
    ElMessage.warning(t('nasub.modelConfig.addEmpty'))
    return
  }
  if (names.length > 100) {
    ElMessage.warning(t('nasub.modelConfig.addLimit'))
    return
  }
  adding.value = true
  try {
    const res = await addModelConfigs({ channelType: table.query.channelType ?? channelTypes.value[0]?.value ?? '', names })
    ElMessage.success(t('nasub.modelConfig.addedOk', { added: res.data.added, skipped: res.data.skipped }))
    addForm.visible = false
    await table.getList()
  } finally {
    adding.value = false
  }
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.name-cell { font-weight: 600; }

.form-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--el-text-color-secondary);
}

.type-card {
  :deep(.el-card__body) { padding: 8px; }
}

.type-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.type-item {
  padding: 8px 10px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  text-align: left;
  font-size: 13px;
  color: var(--el-text-color-regular);
  cursor: pointer;
  transition: background-color 0.2s, color 0.2s;

  &:hover { background: var(--el-fill-color-light); }

  &.is-active {
    background: var(--el-color-primary-light-9);
    color: var(--el-color-primary);
    font-weight: 600;
  }
}
</style>
