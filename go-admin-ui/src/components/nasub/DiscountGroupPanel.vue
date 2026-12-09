<template>
  <div class="discount-group-panel">
    <!-- 说明条：分组是什么、折扣口径与明细入口 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.discountGroup.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id" :actions-width="160">
          <template #search>
            <el-form-item :label="$t('nasub.discountGroup.searchName')">
              <el-input v-model="table.query.name" clearable :placeholder="$t('nasub.discountGroup.namePh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.discountGroup.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.discountGroup.statusAll')">
                <el-option :label="$t('nasub.discountGroup.statusEnabled')" value="enabled" />
                <el-option :label="$t('nasub.discountGroup.statusDisabled')" value="disabled" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button type="primary" @click="openAdd">
              {{ $t('nasub.discountGroup.addTitle') }}
            </el-button>
          </template>

          <el-table-column :label="$t('nasub.discountGroup.colName')" prop="name" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.name }}</span>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用即整组退出选用范围，折扣项原样保留 -->
          <el-table-column :label="$t('nasub.discountGroup.colStatus')" prop="enabled" width="90">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>
          <!-- 优先级与权重是备注性数值：仅登记展示，不参与排序与选用 -->
          <el-table-column :label="$t('nasub.discountGroup.colPriority')" prop="priority" width="90" />
          <el-table-column :label="$t('nasub.discountGroup.colWeight')" prop="weight" width="90" />

          <template #actions="{ row }">
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
            <el-button link type="primary" @click="openDetails(row)">
              {{ $t('nasub.discountGroup.details.open') }}
            </el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.discountGroup.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 明细弹窗：渠道类型 × 模型 × 折扣，整批编辑（后保存者为准） -->
    <DiscountGroupDetailDialog v-model:visible="detailsVisible" :group="detailsGroup" @saved="table.getList()" />

    <!-- 添加/编辑共用弹窗：名字 + 备注性数值（优先级/权重） -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.discountGroup.editTitle') : $t('nasub.discountGroup.addTitle')"
      width="480px"
      top="12vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" v-loading="saving" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.discountGroup.formName')" prop="name">
          <el-input v-model="form.name" clearable :maxlength="64" :placeholder="$t('nasub.discountGroup.formNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.discountGroup.formPriority')">
          <el-input-number v-model="form.priority" :min="0" :max="9999" :step="1" step-strictly />
        </el-form-item>
        <el-form-item :label="$t('nasub.discountGroup.formWeight')">
          <el-input-number v-model="form.weight" :min="0" :max="9999" :step="1" step-strictly />
        </el-form-item>
        <div class="form-hint">{{ $t('nasub.discountGroup.formHint') }}</div>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submit">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import DiscountGroupDetailDialog from '@/components/nasub/DiscountGroupDetailDialog.vue'
import { useTable } from '@/composables'
import {
  listDiscountGroups, addDiscountGroup, updateDiscountGroup, setDiscountGroupStatus,
  type DiscountGroupItem
} from '@/api/nasub'

/**
 * 折扣分组面板（/nasub/admin/discount-groups，配置与运维目录下）：命名的
 * 逐模型折扣目录。状态列是开关——停用即整组退出选用范围；行内「明细」
 * 打开渠道类型 × 模型 × 折扣的编辑弹窗（整批保存，后保存者为准）。优先级
 * 与权重是备注性数值，添加/编辑弹窗里维护、列表里展示，不参与排序与选用。
 */
defineOptions({ name: 'NaSubDiscountGroupPanel' })

const { t } = useI18n()

const table = useTable<DiscountGroupItem, { name?: string; status?: string }>({
  api: q => listDiscountGroups({
    name: q.name, status: q.status, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 状态筛选默认「启用」：进页面先看在用的分组，停用的按需再查
  defaultQuery: () => ({ name: undefined, status: 'enabled' })
})

const saving = ref(false)
// 明细弹窗：挂在当前行上（打开即拉明细）
const detailsVisible = ref(false)
const detailsGroup = ref<DiscountGroupItem | null>(null)
function openDetails(row: DiscountGroupItem) {
  detailsGroup.value = row
  detailsVisible.value = true
}
// 启停按行显示 busy：共享 saving 曾把全部行的开关一起禁用，看不出哪行在忙。
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 添加 / 编辑（共用弹窗：名字 + 备注性数值优先级/权重）----
const formRef = ref<FormInstance>()
const form = reactive<{ visible: boolean; id: number | null; name: string; priority: number; weight: number }>({
  visible: false, id: null, name: '', priority: 0, weight: 0
})

const rules = computed<FormRules>(() => ({
  name: [
    { required: true, message: () => t('nasub.discountGroup.rules.nameRequired'), trigger: 'blur' },
    { max: 64, message: () => t('nasub.discountGroup.rules.nameMax'), trigger: 'blur' }
  ]
}))

function openAdd() {
  form.id = null
  form.name = ''
  form.priority = 0
  form.weight = 0
  form.visible = true
  formRef.value?.clearValidate()
}

function openEdit(row: DiscountGroupItem) {
  form.id = row.id
  form.name = row.name
  form.priority = row.priority ?? 0
  form.weight = row.weight ?? 0
  form.visible = true
  formRef.value?.clearValidate()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  saving.value = true
  try {
    const data = { name: form.name.trim(), priority: form.priority, weight: form.weight }
    if (form.id) {
      await updateDiscountGroup(form.id, data)
    } else {
      await addDiscountGroup(data)
    }
    ElMessage.success(t('nasub.discountGroup.saveOk'))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
}

// ---- 启停：失败回滚开关（响应已被拦截器上报，这里只还原状态）----
async function toggleStatus(row: DiscountGroupItem) {
  pendingRows.value.add(row.id)
  try {
    await setDiscountGroupStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.discountGroup.enableOk' : 'nasub.discountGroup.disableOk'))
    await table.getList()
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.id)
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
  width: 100%;
}
</style>
