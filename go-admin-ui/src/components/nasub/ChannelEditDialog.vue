<template>
  <el-dialog
    :model-value="visible"
    :title="$t('nasub.channels.keyTitle')"
    width="680px"
    :close-on-click-modal="false"
    @update:model-value="emit('update:visible', $event)"
  >
    <div class="form-hint rate-context">{{ channelName }}</div>
    <el-form label-width="auto" @submit.prevent>
      <el-form-item :label="$t('nasub.channels.pool')">
        <el-input :model-value="poolName" disabled />
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.template')">
        <el-input :model-value="templateName" disabled />
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.label')">
        <el-input :model-value="labelText" disabled />
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.type')">
        <el-tag type="info" disable-transitions>{{ typeName(type) }}</el-tag>
        <el-tag class="group-tag" type="success" disable-transitions>{{ group }}</el-tag>
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.models')">
        <el-input :model-value="models" type="textarea" :rows="2" readonly />
        <div class="form-hint">{{ $t('nasub.channels.modelsFromTemplate') }}</div>
      </el-form-item>

      <template v-if="editFields.length > 0">
        <el-divider content-position="left">{{ $t('nasub.channels.dynamicTitle') }}</el-divider>
        <ProviderFields :fields="editFields" :model="form" @set="onFieldSet" />
      </template>

      <!-- 高级选项（仅管理员）：渠道级覆盖模板基线——出现的字段随本次
           修改下发（留空保存即清除该覆盖），改的是这条渠道自己的 spec
           快照，不影响模板与其他渠道。供应商看不到这里：基线对他们是
           服务端强制保留的。 -->
      <el-collapse v-if="props.admin" class="advanced-collapse">
        <el-collapse-item name="advanced" :title="$t('nasub.templates.advancedTitle')">
          <el-form-item :label="$t('nasub.templates.testModel')">
            <el-input v-model="adv.testModel" maxlength="128" />
            <div class="form-hint">{{ $t('nasub.channels.editTestModelHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.autoBan')">
            <el-switch v-model="adv.autoBan" />
            <div class="form-hint">{{ $t('nasub.templates.autoBanHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.tag')">
            <el-input v-model="adv.tag" maxlength="64" />
            <div class="form-hint">{{ $t('nasub.channels.editClearHint') }}</div>
          </el-form-item>
          <el-form-item v-for="f in advJsonFields" :key="f.key" :label="$t(f.labelKey)">
            <el-input v-model="adv[f.key]" type="textarea" :rows="3" class="mono-input" />
            <div class="fmt-row">
              <el-button link size="small" @click="formatAdvJson(f.key)">{{ $t('nasub.templates.formatJson') }}</el-button>
            </div>
            <div class="form-hint">{{ $t(f.hintKey) }}</div>
          </el-form-item>
        </el-collapse-item>
      </el-collapse>

      <el-form-item :label="$t('nasub.channels.key')">
        <el-input
          v-model="form.key"
          type="textarea"
          :rows="3"
          :placeholder="$t('nasub.channels.keyPlaceholder')"
        />
        <div class="form-hint">{{ $t('nasub.channels.keyHint') }}</div>
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :loading="loading" @click="keyRun">
        {{ $t('common.dialogConfirm') }}
      </el-button>
    </template>
  </el-dialog>

  <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProviderFields from '@/components/nasub/ProviderFields.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import {
  buildExtra, channelTypeOf, type ProviderField
} from '@/constants/nasubChannelTypes'
import { setChannelKey, type ChannelItem } from '@/api/nasub'

/**
 * 修改渠道弹窗（原 ChannelsPanel 的 keyDlg 抽出，后台与工作台共用）：
 * 站点/模板/标识/类型/模型只读（领域红线：渠道不可改名改模型），密钥
 * 与上号时填的类型附加配置可改；留空的密钥保持现有凭据。远端全部投放
 * 同步替换；本地密封更新。管理员另带高级基线覆盖（键感知合并），供应
 * 商只带动态字段——服务端角色即规则。
 */
const props = withDefaults(defineProps<{
  /** 弹窗显隐（v-model:visible） */
  visible?: boolean
  /** 管理员形态：带高级基线覆盖与测试模型（供应商端服务端会强制忽略） */
  admin?: boolean
}>(), { visible: false, admin: false })

const emit = defineEmits<{
  'update:visible': [value: boolean]
  /** 保存成功（父级刷新列表） */
  saved: []
}>()

// 可写计算属性：内部代码照常 visible.value = true，实际经 emit 交给父级
const visible = computed({
  get: () => props.visible,
  set: v => emit('update:visible', v)
})

const { t } = useI18n()

const channelId = ref(0)
const channelName = ref('')
const poolName = ref('')
const templateName = ref('')
const labelText = ref('')
const group = ref('')
const models = ref('')
const type = ref(0)
const loading = ref(false)
const form = reactive<Record<string, unknown>>({ key: '' })

const typeName = (id: number) => channelTypeOf(id).name

/** 修改弹窗的类型附加字段：与上号同一份 schema（按渠道类型）。 */
const editFields = computed<ProviderField[]>(() => channelTypeOf(type.value).fields)

// ---- 高级选项（仅管理员）：spec 冻结值的本地编辑态 ----
const adv = reactive(blankAdv())

function blankAdv() {
  return {
    testModel: '', autoBan: true, tag: '',
    modelMapping: '', statusCodeMapping: '', paramOverride: '', headerOverride: ''
  }
}

const advJsonFields = [
  { key: 'modelMapping', labelKey: 'nasub.templates.modelMapping', hintKey: 'nasub.templates.modelMappingHint' },
  { key: 'statusCodeMapping', labelKey: 'nasub.templates.statusCodeMapping', hintKey: 'nasub.templates.statusCodeMappingHint' },
  { key: 'paramOverride', labelKey: 'nasub.templates.paramOverride', hintKey: 'nasub.templates.paramOverrideHint' },
  { key: 'headerOverride', labelKey: 'nasub.templates.headerOverride', hintKey: 'nasub.templates.headerOverrideHint' }
] as const

type AdvJsonKey = typeof advJsonFields[number]['key']

function formatAdvJson(key: AdvJsonKey) {
  const raw = String(adv[key]).trim()
  if (!raw) return
  try {
    adv[key] = JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    ElMessage.error(t('nasub.templates.jsonInvalid', { field: t(`nasub.templates.${key}`) }))
  }
}

/** 管理员保存前的 JSON 就地校验：第一个不合法字段的文案（null = 全过）。 */
function advJsonError(): string | null {
  if (!props.admin) return null
  for (const f of advJsonFields) {
    const raw = String(adv[f.key]).trim()
    if (!raw) continue
    try {
      const parsed: unknown = JSON.parse(raw)
      if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('not an object')
    } catch {
      return t(f.labelKey)
    }
  }
  return null
}

/** 行数据 → 弹窗初始值：密钥空（留空 = 保持），附加配置按远端现值回填。 */
const prefill = (row: ChannelItem): Record<string, unknown> => {
  const model: Record<string, unknown> = { key: '' }
  // 回填源优先 spec 冻结的 edit_extra（完整），远端行字段兜底（旧渠道）
  const src = row.edit_extra ?? {}
  let settings: Record<string, unknown> = {}
  try {
    const rawSettings = src.settings ?? row.settings
    settings = rawSettings ? JSON.parse(rawSettings) as Record<string, unknown> : {}
  } catch { /* settings 非法时按空处理，字段以空起步 */ }
  for (const f of channelTypeOf(row.type).fields) {
    if (f.target === 'other') model[f.key] = src.other ?? row.other ?? ''
    else if (f.target === 'organization') model[f.key] = src.openai_organization ?? row.openai_organization ?? ''
    else if (f.target === 'base_url') model[f.key] = src.base_url ?? row.base_url ?? ''
    else if (f.settingKey) model[f.key] = settings[f.settingKey] ?? ''
  }
  return model
}

const onFieldSet = (key: string, value: unknown) => {
  form[key] = value
}

/** 打开弹窗并按行回填（父级不接触内部状态）。 */
const open = (row: ChannelItem) => {
  channelId.value = row.id
  channelName.value = row.name || row.label
  poolName.value = row.pool_name || `#${row.pool_id}`
  templateName.value = row.template_name || `#${row.template_id ?? ''}`
  labelText.value = row.label
  group.value = row.group
  models.value = row.models
  type.value = row.type
  Object.assign(form, prefill(row))
  // 高级选项（管理员）：spec 冻结值回填——测试模型 + 基线字段（供应商端
  // edit_extra 不带基线，adv 保持默认且不会被提交）
  Object.assign(adv, blankAdv(), {
    testModel: row.spec_test_model || '',
    autoBan: row.edit_extra?.auto_ban == null ? true : row.edit_extra.auto_ban === 1,
    tag: row.edit_extra?.tag || '',
    modelMapping: row.edit_extra?.model_mapping || '',
    statusCodeMapping: row.edit_extra?.status_code_mapping || '',
    paramOverride: row.edit_extra?.param_override || '',
    headerOverride: row.edit_extra?.header_override || ''
  })
  visible.value = true
}

defineExpose({ open })

// ---- proof（channel.save）：管理员二验；供应商免（被拒时回退补验） ----
const { proof, withProof, proofRun } = useProof('channel.save')

// 保存（密钥、附加配置与管理员高级覆盖）
const runKey = async(token: string) => {
  loading.value = true
  try {
    const extra = buildExtra(editFields.value, form) ?? {}
    if (props.admin) {
      // 管理员表单带全量基线键：服务端「出现的替换、空串清除、缺的保留」
      extra.model_mapping = String(adv.modelMapping).trim()
      extra.status_code_mapping = String(adv.statusCodeMapping).trim()
      extra.param_override = String(adv.paramOverride).trim()
      extra.header_override = String(adv.headerOverride).trim()
      extra.auto_ban = adv.autoBan ? 1 : 0
      extra.tag = String(adv.tag).trim()
    }
    const testModel = props.admin ? String(adv.testModel).trim() : undefined
    await setChannelKey(channelId.value, String(form.key ?? ''), extra, token, testModel)
    ElMessage.success(t('nasub.channels.keyOk'))
    visible.value = false
    emit('saved')
  } catch(e) {
    if (!props.admin && String((e as Error)?.message || '').includes(PROOF_REJECTED)) {
      withProof(retryToken => void runKey(retryToken))
      return
    }
    throw e
  } finally {
    loading.value = false
  }
}

const keyRun = () => {
  // 修改路径与上号同一道 Vertex JSON 校验（留空 = 保持密钥时跳过）
  const key = String(form.key ?? '').trim()
  if (key && channelTypeOf(type.value).id === 41 && form.vertexKeyType !== 'api_key') {
    const parts = key.split(/\r?\n/).map(s => s.trim()).filter(Boolean)
    for (let i = 0; i < parts.length; i++) {
      try { JSON.parse(parts[i]) } catch {
        ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: i + 1 }))
        return
      }
    }
  }
  // 高级覆盖的 JSON 就地校验先于 proof 弹窗
  const bad = advJsonError()
  if (bad) {
    ElMessage.error(t('nasub.templates.jsonInvalid', { field: bad }))
    return
  }
  if (props.admin) {
    withProof(token => void runKey(token))
  } else {
    void runKey('')
  }
}
</script>

<style lang="scss" scoped>
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
.group-tag { margin-left: 8px; }
.rate-context { margin-bottom: 12px; }

// 高级选项折叠区（原 ChannelsPanel 同款口径）：等宽 JSON + 格式化按钮
.advanced-collapse {
  width: 100%;
  margin-top: 4px;

  :deep(.el-collapse-item__content) { padding-bottom: 8px; }
}

.mono-input :deep(.el-textarea__inner) {
  font-family: Consolas, 'JetBrains Mono', Menlo, monospace;
  font-size: 12px;
  line-height: 1.5;
}

.fmt-row {
  display: flex;
  justify-content: flex-end;
  width: 100%;
  margin-top: 2px;
}
</style>
