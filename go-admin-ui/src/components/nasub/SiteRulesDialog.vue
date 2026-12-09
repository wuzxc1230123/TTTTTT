<template>
  <el-dialog
    v-model="visible"
    :title="$t('nasub.site.pushRules.title', { name: site?.name ?? '' })"
    width="980px"
    top="8vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <!-- 规则表格：只显示已添加的行（没有数据就是空态）；行内开关即时启停，
         修改与模型明细走弹窗 -->
    <div class="table-toolbar">
      <span class="muted">{{ $t('nasub.site.pushRules.listHint') }}</span>
      <el-button type="primary" @click="openAdd">{{ $t('nasub.site.pushRules.addTitle') }}</el-button>
    </div>
    <el-table v-loading="loading" :data="rows" row-key="channelType" border size="small" class="rules-table">
      <el-table-column :label="$t('nasub.site.pushRules.colType')" min-width="150" fixed="left">
        <template #default="{ row }">{{ typeLabel(row.channelType) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.site.pushRules.colGroup')" min-width="180">
        <template #default="{ row }">
          {{ row.groupArr.join(',') || '—' }}
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.site.pushRules.colSplit')" width="90">
        <template #default="{ row }">{{ row.split }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.site.pushRules.colStatus')" width="80" fixed="right">
        <template #default="{ row }">
          <el-switch v-model="row.enabled" :disabled="rowBusy(row.channelType)" @change="toggleRule(row)" />
        </template>
      </el-table-column>
      <el-table-column :label="$t('common.actions')" width="160" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
          <el-button link type="primary" @click="openModels(row)">{{ $t('nasub.site.pushRules.modelDetails') }}</el-button>
        </template>
      </el-table-column>

      <template #empty>
        <div class="muted">{{ $t('nasub.site.pushRules.emptyHint') }}</div>
      </template>
    </el-table>
    <div class="hints">{{ $t('nasub.site.pushRules.splitHint') }}；{{ $t('nasub.site.pushRules.statusHint') }}</div>

    <!-- 添加弹窗：分类（仅未添加的启用分类）/分组/分流；同分类只能添加一次，
         重复由后端显式拒绝 -->
    <el-dialog
      v-model="addForm.visible"
      :title="$t('nasub.site.pushRules.addTitle')"
      width="480px"
      top="12vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="addFormRef" :model="addForm" :rules="fieldRules" label-width="auto">
        <el-form-item :label="$t('nasub.site.pushRules.colType')" prop="channelType">
          <el-select v-model="addForm.channelType" :placeholder="$t('nasub.site.pushRules.typePh')" class="w-full">
            <el-option v-for="ct in addableTypes" :key="ct.value" :label="ct.name" :value="ct.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.site.pushRules.colGroup')" prop="groupArr">
          <el-select
            v-model="addForm.groupArr"
            multiple
            filterable
            allow-create
            default-first-option
            collapse-tags
            collapse-tags-tooltip
            :placeholder="$t('nasub.site.pushRules.groupPh')"
            :loading="groupsLoading"
            class="w-full"
          >
            <el-option v-for="g in groups" :key="g" :label="g" :value="g" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.site.pushRules.colSplit')" prop="split">
          <el-input-number v-model="addForm.split" :min="1" :max="10" :step="1" :precision="0" controls-position="right" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="addForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submitAdd">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 修改弹窗：分组/分流；分类落库即定不出现 -->
    <el-dialog
      v-model="editForm.visible"
      :title="$t('nasub.site.pushRules.editTitle', { type: typeLabel(editForm.channelType) })"
      width="480px"
      top="12vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="editFormRef" :model="editForm" :rules="fieldRules" label-width="auto">
        <el-form-item :label="$t('nasub.site.pushRules.colGroup')" prop="groupArr">
          <el-select
            v-model="editForm.groupArr"
            multiple
            filterable
            allow-create
            default-first-option
            collapse-tags
            collapse-tags-tooltip
            :placeholder="$t('nasub.site.pushRules.groupPh')"
            :loading="groupsLoading"
            class="w-full"
          >
            <el-option v-for="g in groups" :key="g" :label="g" :value="g" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.site.pushRules.colSplit')" prop="split">
          <el-input-number v-model="editForm.split" :min="1" :max="10" :step="1" :precision="0" controls-position="right" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submitEdit">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 模型明细弹窗（第 2 个弹窗，模型目录同款的管理页形态）：只有添加与
         修改——批量添加、折扣走「修改折扣」弹窗、状态开关启停（停用 = 不推
         送，接管原「不推模型」黑名单）；不做删除，没有折扣清除 -->
    <el-dialog
      v-model="modelsForm.visible"
      :title="$t('nasub.site.pushRules.modelDetailsTitle', { type: typeLabel(modelsForm.channelType) })"
      width="760px"
      top="8vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <div class="models-panel">
        <!-- 搜索栏：数据已在本地，关键字与状态过滤都是客户端口径 -->
        <el-form inline class="models-search" @submit.prevent>
          <el-form-item :label="$t('nasub.site.pushRules.searchModel')">
            <el-input v-model="modelsQuery.keyword" clearable :placeholder="$t('nasub.site.pushRules.keywordPh')" class="kw-input" />
          </el-form-item>
          <el-form-item :label="$t('nasub.site.pushRules.searchStatus')">
            <el-select v-model="modelsQuery.status" class="status-select">
              <el-option :label="$t('nasub.site.pushRules.statusAll')" value="all" />
              <el-option :label="$t('nasub.site.pushRules.statusEnabled')" value="enabled" />
              <el-option :label="$t('nasub.site.pushRules.statusDisabled')" value="disabled" />
            </el-select>
          </el-form-item>
        </el-form>

        <!-- 工具栏：批量启停 + 批量添加（依赖勾选的按钮禁用态一眼可辨） -->
        <div class="models-toolbar">
          <el-button plain :disabled="!selectedLines.length || modelsSaving" @click="batchSet(false)">
            {{ $t('nasub.site.pushRules.batchDisable') }}
          </el-button>
          <el-button plain :disabled="!selectedLines.length || modelsSaving" @click="batchSet(true)">
            {{ $t('nasub.site.pushRules.batchEnable') }}
          </el-button>
          <el-button type="primary" :disabled="modelsSaving" @click="openAddModels">
            {{ $t('nasub.site.pushRules.batchAddModels') }}
          </el-button>
        </div>

        <el-table
          ref="modelsTableRef"
          :data="pagedLines"
          row-key="model"
          border
          size="small"
          max-height="360"
          class="models-table"
          @selection-change="onSelectionChange"
        >
          <el-table-column type="selection" width="42" reserve-selection />
          <el-table-column :label="$t('nasub.site.pushRules.colModel')" min-width="180" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.model }}</span>
            </template>
          </el-table-column>
          <!-- 折扣逐模型一档：只读展示，操作列的「修改折扣」弹窗改 -->
          <el-table-column :label="$t('nasub.site.pushRules.colRate')" width="100">
            <template #default="{ row }">
              <span class="rate-cell">{{ row.rate.toFixed(2) }}</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用 = 不推送（原「不推模型」由它接管） -->
          <el-table-column :label="$t('nasub.site.pushRules.colStatus')" width="80">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="modelsSaving" @change="toggleModelLine(row)" />
            </template>
          </el-table-column>
          <el-table-column :label="$t('common.actions')" width="110">
            <template #default="{ row }">
              <el-button link type="primary" @click="openRate(row)">{{ $t('nasub.site.pushRules.editRate') }}</el-button>
            </template>
          </el-table-column>
          <template #empty>
            <div class="muted">{{ $t('nasub.site.pushRules.modelsEmpty') }}</div>
          </template>
        </el-table>

        <el-pagination
          v-model:current-page="modelsQuery.page"
          v-model:page-size="modelsQuery.size"
          :total="filteredLines.length"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next, jumper"
          class="models-pager"
        />
      </div>

      <!-- 批量添加弹窗：下拉多选「模型配置」里该分类已启用的模型（已加入
           明细的名字不再出现），专门的折扣框给这批模型统一折扣（留 1 =
           面值，加入后可在列表里逐行改） -->
      <el-dialog
        v-model="addModelsForm.visible"
        :title="$t('nasub.site.pushRules.batchAddModels')"
        width="560px"
        top="14vh"
        append-to-body
        :close-on-click-modal="false"
        class="ga-dlg"
      >
        <el-form label-width="auto">
          <el-form-item :label="$t('nasub.site.pushRules.colModel')">
            <el-select
              v-model="addModelsForm.picks"
              multiple
              filterable
              collapse-tags
              collapse-tags-tooltip
              :loading="catalogLoading"
              :placeholder="$t('nasub.site.pushRules.addModelsPh')"
              class="w-full"
            >
              <el-option v-for="name in addableCatalog" :key="name" :label="name" :value="name" />
            </el-select>
            <div class="form-hint">{{ $t('nasub.site.pushRules.addModelsHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.site.pushRules.colRate')">
            <el-input-number
              v-model="addModelsForm.rate"
              :min="0"
              :max="2"
              :step="0.1"
              :precision="2"
              controls-position="right"
            />
          </el-form-item>
        </el-form>
        <template #footer>
          <el-button @click="addModelsForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
          <el-button type="primary" :disabled="modelsSaving" @click="submitAddModels">{{ $t('common.dialogConfirm') }}</el-button>
        </template>
      </el-dialog>

      <!-- 修改折扣弹窗：一次只动一个模型，确定即落库 -->
      <el-dialog
        v-model="rateForm.visible"
        :title="$t('nasub.site.pushRules.editRateTitle', { model: rateForm.model })"
        width="440px"
        top="16vh"
        append-to-body
        :close-on-click-modal="false"
        class="ga-dlg"
      >
        <el-form label-width="auto" @submit.prevent>
          <el-form-item :label="$t('nasub.site.pushRules.colModel')">
            <span class="rate-model-name">{{ rateForm.model }}</span>
          </el-form-item>
          <el-form-item :label="$t('nasub.site.pushRules.colRate')">
            <el-input-number
              v-model="rateForm.rate"
              :min="0"
              :max="2"
              :step="0.1"
              :precision="2"
              controls-position="right"
              :disabled="modelsSaving"
            />
            <div class="form-hint">{{ $t('nasub.site.pushRules.rateFormHint') }}</div>
          </el-form-item>
        </el-form>
        <template #footer>
          <el-button @click="rateForm.visible = false">{{ $t('common.dialogCancel') }}</el-button>
          <el-button type="primary" :disabled="modelsSaving" @click="submitRate">{{ $t('common.dialogConfirm') }}</el-button>
        </template>
      </el-dialog>

      <template #footer>
        <div class="footer-bar">
          <span class="muted">{{ $t('nasub.site.pushRules.modelsFooterHint') }}</span>
          <el-button @click="modelsForm.visible = false">{{ $t('common.close') }}</el-button>
        </div>
      </template>
    </el-dialog>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import {
  listSitePushRules, addSitePushRule, updateSitePushRule, setSitePushRuleStatus, listSiteGroups,
  listChannelTypes, listModelConfigs, type SiteItem, type ChannelTypeItem
} from '@/api/nasub'

/**
 * 站点推送规则弹窗（站点管理页行内「推送规则」入口）：表格按需添加——
 * 只显示已添加的行（没有数据就是空态），「添加规则」与「修改」走弹窗表
 * 单（同站点同分类至多一条，重复由后端显式拒绝），行内开关即时启停
 * （失败回滚）；「模型明细」打开第二个弹窗，按模型目录页的形态管理逐模
 * 型折扣与启停——只有添加与修改两种写操作（停用 = 不推送），每次操作当
 * 场落库（失败回滚），不在明细里的模型按面值正常推送。
 */
defineOptions({ name: 'NaSubSiteRulesDialog' })

const props = defineProps<{ site: SiteItem | null }>()
const visible = defineModel<boolean>('visible', { default: false })

const { t } = useI18n()

// 分类显示名查目录（name 落库，不进 i18n）；目录没挂着的 value 回退原样
const typeCatalog = ref<ChannelTypeItem[]>([])
const typeLabel = (value: string) =>
  typeCatalog.value.find(ct => ct.value === value)?.name ?? value

interface ModelLine {
  model: string
  rate: number
  enabled: boolean
}
interface RuleRow {
  id: number
  channelType: string
  groupArr: string[]
  split: number
  models: ModelLine[]
  enabled: boolean
}
const rows = ref<RuleRow[]>([])
const loading = ref(false)
const saving = ref(false)
// 启停按行显示 busy：共享 saving 会把全部行的开关一起禁用
const pendingRows = ref<Set<string>>(new Set())
const rowBusy = (key: string) => pendingRows.value.has(key)

// ---- 上游分组：每次实时经站点凭据拉取（无缓存） ----
const groups = ref<string[]>([])
const groupsLoading = ref(false)

async function load() {
  if (!props.site) return
  loading.value = true
  try {
    const [ruleRes, groupRes, typeRes] = await Promise.all([
      listSitePushRules(props.site.id),
      listSiteGroups(props.site.id),
      listChannelTypes()
    ])
    typeCatalog.value = typeRes.data ?? []
    rows.value = (ruleRes.data.list ?? []).map(r => ({
      id: r.id, channelType: r.channelType,
      groupArr: r.groupName ? r.groupName.split(',').filter(Boolean) : [],
      split: r.split,
      models: (r.models ?? []).map(l => ({ model: l.model, rate: l.rate, enabled: l.enabled })),
      enabled: r.enabled
    }))
    groups.value = groupRes.data.groups ?? []
  } finally {
    loading.value = false
  }
}

// immediate：以 visible=true 就地挂载（父组件行内渲染）也能首拉
watch(visible, v => {
  if (v) void load()
}, { immediate: true })

// ---- 启停：切换即保存（失败回滚；响应已被拦截器上报，这里只还原状态）----
async function toggleRule(row: RuleRow) {
  if (!props.site) return
  pendingRows.value.add(row.channelType)
  try {
    await setSitePushRuleStatus(props.site.id, row.channelType, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.site.pushRules.enableOk' : 'nasub.site.pushRules.disableOk'))
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.channelType)
  }
}

// ---- 添加 / 修改弹窗：分类只列「启用且未添加」的；字段校验共用 ----
const addableTypes = computed(() => {
  const enabled = typeCatalog.value.filter(ct => ct.enabled)
  const added = new Set(rows.value.map(r => r.channelType))
  return enabled.filter(ct => !added.has(ct.value))
})

const addFormRef = ref<FormInstance>()
const editFormRef = ref<FormInstance>()
const addForm = reactive({ visible: false, channelType: '', groupArr: [] as string[], split: 1 })
const editForm = reactive({ visible: false, id: 0, channelType: '', groupArr: [] as string[], split: 1 })
const fieldRules: FormRules = {
  channelType: [{ required: true, message: () => t('nasub.site.pushRules.rules.typeRequired'), trigger: 'change' }],
  groupArr: [{
    required: true,
    validator: (_rule, value: string[], callback) => {
      if (!value || !value.length) callback(new Error(t('nasub.site.pushRules.rules.groupRequired')))
      else callback()
    },
    trigger: 'change'
  }],
  split: [{ required: true, message: () => t('nasub.site.pushRules.rules.splitRequired'), trigger: 'blur' }]
}

function openAdd() {
  if (!addableTypes.value.length) {
    ElMessage.info(t('nasub.site.pushRules.allAdded'))
    return
  }
  addForm.channelType = ''
  addForm.groupArr = []
  addForm.split = 1
  addForm.visible = true
  addFormRef.value?.clearValidate()
}

async function submitAdd() {
  const valid = await addFormRef.value?.validate().catch(() => false)
  if (!valid || !props.site) return
  saving.value = true
  try {
    await addSitePushRule(props.site.id, {
      channelType: addForm.channelType,
      groupName: addForm.groupArr.join(','),
      split: addForm.split
    })
    ElMessage.success(t('nasub.site.pushRules.addOk'))
    addForm.visible = false
    await load()
  } finally {
    saving.value = false
  }
}

function openEdit(row: RuleRow) {
  editForm.id = row.id
  editForm.channelType = row.channelType
  editForm.groupArr = [...row.groupArr]
  editForm.split = row.split
  editForm.visible = true
  editFormRef.value?.clearValidate()
}

async function submitEdit() {
  const valid = await editFormRef.value?.validate().catch(() => false)
  if (!valid || !props.site) return
  saving.value = true
  try {
    // 分组/分流之外的字段不动——按当前行值原样回传
    const row = rows.value.find(r => r.id === editForm.id)
    await updateSitePushRule(props.site.id, editForm.id, {
      groupName: editForm.groupArr.join(','),
      split: editForm.split,
      models: (row?.models ?? []).map(l => ({ ...l }))
    })
    ElMessage.success(t('nasub.site.pushRules.saveOk'))
    editForm.visible = false
    await load()
  } finally {
    saving.value = false
  }
}

// ---- 模型明细弹窗（模型目录同款的管理页）：数据整表在本地，搜索/过滤/
//      分页全客户端；写操作（改折扣/启停/批量/添加）当场落库，失败回滚到
//      最近一次成功状态 ----
const modelsForm = reactive({ visible: false, id: 0, channelType: '' })
const modelLines = ref<ModelLine[]>([])
const modelsSaving = ref(false)
// 最近一次成功落库的明细快照：失败回滚的还原点
let lastGood: ModelLine[] = []

const modelsQuery = reactive({ keyword: '', status: 'all', page: 1, size: 10 })

const filteredLines = computed(() => {
  const kw = modelsQuery.keyword.trim().toLowerCase()
  return modelLines.value
    .filter(l => modelsQuery.status === 'all' || (modelsQuery.status === 'enabled') === l.enabled)
    .filter(l => !kw || l.model.toLowerCase().includes(kw))
    .sort((a, b) => (a.model < b.model ? -1 : a.model > b.model ? 1 : 0))
})

const pagedLines = computed(() =>
  filteredLines.value.slice((modelsQuery.page - 1) * modelsQuery.size, modelsQuery.page * modelsQuery.size)
)

// 过滤条件变化回第一页；列表变短（停用被筛掉等）把页码夹回合法范围
watch(() => [modelsQuery.keyword, modelsQuery.status], () => {
  modelsQuery.page = 1
})
watch(() => filteredLines.value.length, () => {
  const max = Math.max(1, Math.ceil(filteredLines.value.length / modelsQuery.size))
  if (modelsQuery.page > max) modelsQuery.page = max
})

function openModels(row: RuleRow) {
  modelsForm.id = row.id
  modelsForm.channelType = row.channelType
  modelLines.value = row.models.map(l => ({ ...l }))
  lastGood = modelLines.value.map(l => ({ ...l }))
  modelsQuery.keyword = ''
  modelsQuery.status = 'all'
  modelsQuery.page = 1
  addModelsForm.visible = false
  modelsForm.visible = true
}

// 落库走串行链：上一次写还没回来时，后续改动排队依次提交；行数据以本地
// 为准同步回主表行（后端归一与本地口径一致：trim/保序去重）
let saveChain: Promise<unknown> = Promise.resolve()

function persistModels(okKey?: string) {
  if (!props.site) return
  const row = rows.value.find(r => r.id === modelsForm.id)
  if (!row) return
  const siteId = props.site.id
  modelsSaving.value = true
  const run = async() => {
    try {
      await updateSitePushRule(siteId, modelsForm.id, {
        groupName: row.groupArr.join(','),
        split: row.split,
        models: modelLines.value.map(l => ({ model: l.model, rate: l.rate, enabled: l.enabled }))
      })
      lastGood = modelLines.value.map(l => ({ ...l }))
      row.models = modelLines.value.map(l => ({ ...l }))
      if (okKey) ElMessage.success(t(okKey))
    } catch {
      // 拦截器已报错；本地回滚到最近一次成功状态
      modelLines.value.splice(0, modelLines.value.length, ...lastGood.map(l => ({ ...l })))
    } finally {
      modelsSaving.value = false
    }
  }
  saveChain = saveChain.then(run, run)
}

function toggleModelLine(line: ModelLine) {
  persistModels(line.enabled ? 'nasub.site.pushRules.enableOk' : 'nasub.site.pushRules.disableOk')
}

// ---- 修改折扣：表格里折扣只读展示，走弹窗一次改一个；确定即落库 ----
const rateForm = reactive({ visible: false, model: '', rate: 1 })

function openRate(line: ModelLine) {
  rateForm.model = line.model
  rateForm.rate = line.rate
  rateForm.visible = true
}

function submitRate() {
  const line = modelLines.value.find(l => l.model === rateForm.model)
  if (!line) return
  // 折扣框被清空时兜回面值 1
  line.rate = rateForm.rate === null || rateForm.rate === undefined ? 1 : rateForm.rate
  persistModels()
  rateForm.visible = false
}

// ---- 批量启停：勾选跨页保留（reserve-selection），一次落库 ----
const modelsTableRef = ref()
const selectedLines = ref<ModelLine[]>([])

function onSelectionChange(selected: ModelLine[]) {
  selectedLines.value = selected
}

function batchSet(enabled: boolean) {
  if (!selectedLines.value.length) {
    ElMessage.warning(t('nasub.site.pushRules.emptySelection'))
    return
  }
  for (const line of selectedLines.value) line.enabled = enabled
  persistModels(enabled ? 'nasub.site.pushRules.enableOk' : 'nasub.site.pushRules.disableOk')
  modelsTableRef.value?.clearSelection()
}

// ---- 批量添加：下拉多选「模型配置」里该分类已启用的模型（已加入明细的
//      名字剔除），专门的折扣框统一给这批模型折扣；新增默认启用 ----
const MODEL_MAX = 500
const addModelsForm = reactive({ visible: false, picks: [] as string[], rate: 1 })
const catalogOptions = ref<string[]>([])
const catalogLoading = ref(false)

// 每次打开都现拉目录——「模型配置」页刚维护过的名单这里立刻跟上
async function loadCatalog() {
  if (!modelsForm.channelType) return
  catalogLoading.value = true
  try {
    const res = await listModelConfigs({ channelType: modelsForm.channelType, status: 'enabled', pageIndex: 1, pageSize: 1000 })
    catalogOptions.value = (res.data.list ?? []).map(m => m.model)
  } finally {
    catalogLoading.value = false
  }
}

// 目录里已加入明细的名字不再进下拉
const addableCatalog = computed(() => {
  const existing = new Set(modelLines.value.map(l => l.model))
  return catalogOptions.value.filter(name => !existing.has(name))
})

function openAddModels() {
  addModelsForm.picks = []
  addModelsForm.rate = 1
  catalogOptions.value = []
  addModelsForm.visible = true
  void loadCatalog()
}

function submitAddModels() {
  if (!addModelsForm.picks.length) {
    ElMessage.warning(t('nasub.site.pushRules.addEmpty'))
    return
  }
  const existing = new Set(modelLines.value.map(l => l.model))
  const fresh = addModelsForm.picks.filter(name => !existing.has(name))
  const skipped = addModelsForm.picks.length - fresh.length
  if (!fresh.length) {
    ElMessage.warning(t('nasub.site.pushRules.addedNone'))
    return
  }
  if (modelLines.value.length + fresh.length > MODEL_MAX) {
    ElMessage.warning(t('nasub.site.pushRules.modelsLimit'))
    return
  }
  // 折扣框被清空时兜回面值 1
  const rate = addModelsForm.rate === null || addModelsForm.rate === undefined ? 1 : addModelsForm.rate
  for (const name of fresh) modelLines.value.push({ model: name, rate, enabled: true })
  persistModels()
  ElMessage.success(t('nasub.site.pushRules.addedOk', { added: fresh.length, skipped }))
  addModelsForm.picks = []
  addModelsForm.rate = 1
  addModelsForm.visible = false
}

// 行清单与添加弹窗的选择状态给测试留一个口（el-select 在 jsdom 下 stub，
// 选值链路经这里受控驱动）
defineExpose({ rows, modelLines, addModelsForm })
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.table-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 8px;
}

.rules-table {
  :deep(.el-select) { width: 100%; }
  :deep(.el-input-number) { width: 110px; }
}

.w-full { width: 100%; }

.models-panel {
  .models-search {
    margin-bottom: 4px;

    .kw-input { width: 200px; }
    .status-select { width: 120px; }
  }

  .models-toolbar {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-bottom: 8px;
  }

  .models-table {
    .name-cell { font-weight: 600; }

    .rate-cell { font-variant-numeric: tabular-nums; }
  }

  .models-pager {
    margin-top: 10px;
    justify-content: flex-end;
  }
}

.form-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--el-text-color-secondary);
}

.rate-model-name { font-weight: 600; }

.footer-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;

  .muted { font-size: 12px; }
}

.hints {
  margin-top: 8px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
