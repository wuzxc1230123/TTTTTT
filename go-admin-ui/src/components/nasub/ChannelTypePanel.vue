<template>
  <div class="channel-type-panel">
    <!-- 说明条：目录驱动什么、停用口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.channelType.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id" :actions-width="120" :paginated="false">
          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.channelType.addTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.channelType.colValue')" prop="value" min-width="160">
            <template #default="{ row }">
              <span class="value-cell">{{ row.value }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channelType.colName')" prop="name" min-width="200">
            <template #default="{ row }">
              <span>{{ row.name }}</span>
            </template>
          </el-table-column>
          <!-- 类型码：new-api 的数字渠道类型号，上传密钥推送建渠道取它 -->
          <el-table-column :label="$t('nasub.channelType.colNewApiType')" width="120">
            <template #default="{ row }">
              <span v-if="row.typeCode > 0" class="value-cell">{{ row.typeCode }}</span>
              <el-tag v-else type="warning" size="small">{{ $t('nasub.channelType.typeCodeMissing') }}</el-tag>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用 = 从模型配置菜单、批量添加校验与站点推送规则中撤下 -->
          <el-table-column :label="$t('nasub.channelType.colStatus')" width="90">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.channelType.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 新增/编辑共用弹窗：value 只在新建时可填（创建后锁定，改了它存量
         模型名单与站点规则行就成了孤儿） -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.channelType.editTitle') : $t('nasub.channelType.addTitle')"
      width="480px"
      top="12vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.channelType.formValue')" prop="value">
          <el-input
            v-model="form.value"
            clearable
            :maxlength="32"
            :disabled="!!form.id"
            :placeholder="$t('nasub.channelType.valuePh')"
          />
          <div class="form-hint">{{ form.id ? $t('nasub.channelType.valueLocked') : $t('nasub.channelType.valueHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.channelType.formName')" prop="name">
          <el-input v-model="form.name" clearable :maxlength="64" :placeholder="$t('nasub.channelType.namePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.channelType.formNewApiType')" prop="typeCode">
          <el-input-number v-model="form.typeCode" :min="0" :max="9999" controls-position="right" />
          <div class="form-hint">{{ $t('nasub.channelType.typeCodeHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submit">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listChannelTypes, addChannelType, updateChannelType, setChannelTypeStatus, type ChannelTypeItem
} from '@/api/nasub'

/**
 * 渠道分类管理面板（/nasub/admin/channel-types，配置与运维目录下）：nasub
 * 内部分类学的唯一维护面——模型配置页左侧菜单、批量添加校验、站点推送
 * 规则的行序与默认行都以这里的目录为准。只有新建/改名/启停三种写操作，
 * 不做删除：分类被模型名单与站点规则行引用，停用即撤下，历史数据保留。
 */
defineOptions({ name: 'NaSubChannelTypePanel' })

const { t } = useI18n()

// 目录是小而稳定的清单，不做服务端分页：一次拉全量交给 ProTable 展示
const table = useTable<ChannelTypeItem, Record<string, never>>({
  api: listChannelTypes,
  idKey: 'id',
  paginated: false,
  defaultQuery: () => ({})
})

const saving = ref(false)
// 启停按行显示 busy：共享 saving 会把全部行的开关一起禁用，看不出哪行在忙
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 新增 / 编辑（共用弹窗）----
const formRef = ref<FormInstance>()
const form = reactive<{ visible: boolean; id: number | null; value: string; name: string; typeCode: number }>({
  visible: false, id: null, value: '', name: '', typeCode: 0
})
const rules: FormRules = {
  value: [
    { required: true, message: () => t('nasub.channelType.rules.valueRequired'), trigger: 'blur' },
    {
      validator: (_rule, value: string, callback) => {
        if (!/^[a-z][a-z0-9_]*$/.test(value.trim())) callback(new Error(t('nasub.channelType.rules.valueFormat')))
        else callback()
      },
      trigger: 'blur'
    }
  ],
  name: [
    { required: true, message: () => t('nasub.channelType.rules.nameRequired'), trigger: 'blur' },
    { max: 64, message: () => t('nasub.channelType.rules.nameMax'), trigger: 'blur' }
  ]
}

function openAdd() {
  form.id = null
  form.value = ''
  form.name = ''
  form.typeCode = 0
  form.visible = true
  formRef.value?.clearValidate()
}

function openEdit(row: ChannelTypeItem) {
  form.id = row.id
  form.value = row.value
  form.name = row.name
  form.typeCode = row.typeCode
  form.visible = true
  formRef.value?.clearValidate()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  saving.value = true
  try {
    if (form.id) {
      await updateChannelType(form.id, { value: form.value, name: form.name.trim(), typeCode: form.typeCode })
    } else {
      await addChannelType({ value: form.value.trim(), name: form.name.trim(), typeCode: form.typeCode })
    }
    ElMessage.success(t('nasub.channelType.saveOk'))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
}

// ---- 启停：失败回滚开关（响应已被拦截器上报，这里只还原状态）----
async function toggleStatus(row: ChannelTypeItem) {
  pendingRows.value.add(row.id)
  try {
    await setChannelTypeStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.channelType.enableOk' : 'nasub.channelType.disableOk'))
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

.value-cell { font-weight: 600; font-family: var(--el-font-family-mono, monospace); }

.form-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--el-text-color-secondary);
  width: 100%;
}
</style>
