<template>
  <el-dialog
    :model-value="visible"
    :title="$t('nasub.channels.keyTitle')"
    width="960px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
    @update:model-value="emit('update:visible', $event)"
  >
    <!-- 表单结构对齐渠道模板弹窗：顶部只读身份区（站点/模板/标识/类型），
         配置主体在 Tabs 里——只允许修改配置数据，身份与归属不可改。 -->
    <el-form label-width="auto" @submit.prevent>
      <div class="form-hint rate-context">{{ channelName }}</div>

      <!-- 只读身份区（模板弹窗同款顶部布局）：渠道不可改名/换模板/换站点，
           标识是批次锚点（同步与找回按它），一律只读 -->
      <el-form-item :label="$t('nasub.channels.label')">
        <el-input :model-value="labelText" disabled />
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.pool')">
        <el-input :model-value="poolName" disabled />
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.template')">
        <el-input :model-value="templateName" disabled />
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.type')">
        <el-tag type="info" disable-transitions>{{ typeName(type) }}</el-tag>
        <el-tag class="group-tag" type="success" disable-transitions>{{ group }}</el-tag>
      </el-form-item>

      <!-- 配置主体（可改的全部）：模型 / 密钥 / 类型附加 / 模型映射 /
           RPM / 代理。模型映射 · RPM · 代理预填自批次主表（提交表单原样），
           spec 冻结值兜底。 -->
      <el-tabs v-model="editTab" class="edit-tabs">
        <el-tab-pane :label="$t('nasub.templates.tabBasic')" name="basic">
          <el-form-item :label="$t('nasub.channels.models')" required>
            <!-- 模型候选 = 模板全量 ∪ 渠道现值（完整展示、可增删），模板弹窗
                 同款多选下拉；候选拉不到时回退自由编辑的文本域（服务端仍按
                 模板校验）——模型永远可改，不因基线缺失退化为只读 -->
            <el-select
              v-if="modelCandidates.length"
              v-model="modelRange"
              multiple
              filterable
              :reserve-keyword="false"
              :loading="baselineLoading"
              style="width: 100%"
            >
              <el-option v-for="m in modelCandidates" :key="m" :label="m" :value="m" />
            </el-select>
            <el-input v-else v-model="modelsText" type="textarea" :rows="2" placeholder="gpt-4o,gpt-4o-mini" />
            <div v-if="modelCandidates.length" class="form-hint">{{ $t('nasub.channels.modelsRangeHint') }}</div>
            <div v-else class="form-hint">{{ $t('nasub.channels.modelsFreeHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.channels.key')">
            <el-input
              v-model="form.key"
              type="textarea"
              :rows="3"
              :placeholder="$t('nasub.channels.keyPlaceholder')"
              :class="{ 'key-textarea-invalid': keyBadAt > 0 }"
              :aria-invalid="keyBadAt > 0 || undefined"
            />
            <!-- Vertex JSON 凭据：坏了哪一段就地说明，不等提交才报 -->
            <p v-if="keyBadAt > 0" class="key-json-error">
              {{ $t('nasub.channels.tf.keyNotJson', { n: keyBadAt }) }}
            </p>
            <div class="form-hint">{{ $t('nasub.channels.keyHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 路由与映射：类型附加配置（随类型 schema，spec 现值回填）+ 模型
             映射（预填自批次主表，双角色可改，空串保存 = 清除） -->
        <el-tab-pane :label="$t('nasub.templates.tabRouting')" name="routing">
          <ProviderFields
            v-if="editFields.length > 0"
            :fields="editFields"
            :model="form"
            :template-other="templateOther"
            @set="onFieldSet"
          />
          <el-form-item :label="$t('nasub.upload.modelMapping')">
            <!-- 键候选 = 模板全量 ∪ 渠道现值：可视化行是组合框，可按规则批量生成映射 -->
            <CodeJsonEditor
              v-model="modelMapping"
              field="modelMapping"
              mapping
              :name="$t('nasub.upload.modelMapping')"
              :example="MAPPING_EXAMPLE"
              :key-options="modelCandidates"
              :rows="4"
              :templates="mmDefaults"
            />
            <div class="form-hint">{{ $t('nasub.channels.supplyPrefillHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 测试与运维：出口代理与 RPM（双角色，预填自批次主表）。
             管理员的高级基线覆盖（auto_ban/标签/状态码映射/参数与请求头
             覆盖）不在本弹窗——渠道编辑只动自己的配置数据，模板基线保持
             spec 冻结值（服务端：请求缺的键一律保留）。 -->
        <el-tab-pane :label="$t('nasub.templates.tabOps')" name="ops">
          <el-form-item :label="$t('nasub.upload.proxyLabel')">
            <el-input v-model="relay.proxy" :placeholder="$t('nasub.channels.relayProxyPh')" clearable />
            <div class="form-hint">{{ $t('nasub.channels.supplyPrefillHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.upload.rpmEnable')">
            <el-switch v-model="relay.rpmEnabled" />
          </el-form-item>
          <template v-if="relay.rpmEnabled">
            <el-form-item :label="$t('nasub.upload.rpmCap')">
              <el-input-number v-model="relay.rpmLimit" :min="0" :max="1000000" :step="100" controls-position="right" />
            </el-form-item>
            <el-form-item :label="$t('nasub.upload.rpmRamp')">
              <el-input-number v-model="relay.rpmRamp" :min="0" :max="60" :step="1" controls-position="right" />
              <div class="form-hint">{{ $t('nasub.upload.rpmRampHint') }}</div>
            </el-form-item>
          </template>
        </el-tab-pane>
      </el-tabs>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :loading="loading" @click="keyRun">
        {{ $t('common.dialogConfirm') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProviderFields from '@/components/nasub/ProviderFields.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import { guardJsonFields } from '@/composables/jsonFieldGuard'
import { MAPPING_EXAMPLE } from '@/constants/jsonField'
import { vertexJsonBadAt } from '@/constants/channelKeyMode'
import {
  buildExtra, channelTypeOf, providerJsonFields, type ProviderField
} from '@/constants/nasubChannelTypes'
import {
  listChannelTypes, setChannelKey, type ChannelItem, type ChannelTypeView
} from '@/api/nasub'

/**
 * 修改渠道弹窗（后台与工作台共用，表单风格对齐渠道模板弹窗：顶部只读
 * 身份区 + 配置 Tabs）。只允许修改配置数据：可用模型 / 密钥 / 类型附加 /
 * 模型映射 / RPM / 代理；标识、站点、模板、类型、分组只读——标识是批次
 * 锚点，渠道不可改名换模板。模型映射 · RPM · 代理预填自批次主表
 * （supply_config，提交表单原样），spec 冻结值兜底；管理员的高级基线
 * 覆盖（auto_ban/标签/覆盖类）已移出本弹窗——请求不带这些键，服务端
 * 保留 spec 冻结值。模型候选 = 模板全量 ∪ 渠道现值，多选下拉完整展示
 * 可增删（模板弹窗同款）；候选拉不到时回退可自由编辑的文本域——模型
 * 永远可改。密钥不落库（方案 B）：留空 = 保持各站点现有密钥，新密钥随
 * 保存推送到全部投放站点，系统只存渠道与站点的 id 对应关系。
 */
const props = withDefaults(defineProps<{
  /** 弹窗显隐（v-model:visible） */
  visible?: boolean
  /** 兼容保留：供应商/管理员现在共用同一份配置面（服务端角色即规则） */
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
const type = ref(0)
const loading = ref(false)
const baselineLoading = ref(false)
const form = reactive<Record<string, unknown>>({ key: '' })
const editTab = ref('basic')

const typeName = (id: number) => channelTypeOf(id).name

/** Vertex JSON 凭据（type 41 非 api_key 模式）：第一段非法 JSON 的序号
 *  （1 起；0 = 全合法）。与上号页、提交闸门同一函数——就地红框说的和
 *  保存时拦的是同一件事。 */
const keyBadAt = computed(() => {
  const key = String(form.key ?? '').trim()
  if (!key || channelTypeOf(type.value).id !== 41 || form.vertexKeyType === 'api_key') return 0
  return vertexJsonBadAt(key)
})

/** 逗号串 → 去重后的模型名数组（与后端 ModelList 同口径）。 */
const splitModels = (s: string) => {
  const out: string[] = []
  for (const m of s.split(',')) {
    const name = m.trim()
    if (name && !out.includes(name)) out.push(name)
  }
  return out
}

/** 集合等价（忽略顺序）：勾选与现值相同则不下发 models（缺省 = 不动）。 */
const sameModels = (a: string[], b: string[]) => {
  const sa = [...a].sort()
  const sb = [...b].sort()
  return sa.length === sb.length && sa.every((m, i) => m === sb[i])
}

/** 修改弹窗的类型附加字段：与上号同一份 schema（按渠道类型）。 */
const editFields = computed<ProviderField[]>(() => channelTypeOf(type.value).fields)

// ---- 模型：候选（模板全量 ∪ 现值）与勾选（可增删）----
const modelCandidates = ref<string[]>([])
const modelRange = ref<string[]>([])
const currentModels = ref<string[]>([])
/** 候选拉不到时的自由编辑口径（逗号分隔文本域）。 */
const modelsText = ref('')

// ---- 模型映射（双角色，主表预填）与「填入默认选项」基线 ----
const modelMapping = ref('')
const mmDefaults = ref<{ label: string; value: string }[]>([])
const templateOther = ref('')
const typeCache = ref<ChannelTypeView[]>([])

/** 打开弹窗时按渠道的模板拉一次基线：模型候选（模板全量 ∪ 现值）与
 *  映射/区域基线供「填入默认选项」；拉取失败只是没有按钮且模型退回
 *  自由编辑文本域，不阻塞编辑。 */
async function loadTemplateBaseline(templateId?: number) {
  mmDefaults.value = []
  templateOther.value = ''
  if (!templateId) return
  baselineLoading.value = true
  try {
    if (typeCache.value.length === 0) {
      const res = await listChannelTypes()
      typeCache.value = ((res.data ?? []) as unknown as ChannelTypeView[])
    }
    const tpl = typeCache.value.find(tp => tp.template_id === templateId)
    const mm = tpl?.model_mapping?.trim() ?? ''
    const list: { label: string; value: string }[] = []
    if (mm) list.push({ label: t('nasub.upload.vxFillDefault'), value: mm })
    list.push({ label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' })
    mmDefaults.value = list
    templateOther.value = tpl?.other?.trim() ?? ''
    // 候选 = 模板全量 ∪ 渠道现值（模板已移除但渠道还挂着的模型保留可选）
    const tplModels = tpl ? splitModels(tpl.models) : []
    for (const m of currentModels.value) {
      if (!tplModels.includes(m)) tplModels.push(m)
    }
    modelCandidates.value = tplModels
    modelRange.value = [...currentModels.value]
  } catch { /* 基线拉不到就没有按钮，模型走自由编辑 */ } finally {
    baselineLoading.value = false
    if (modelCandidates.value.length === 0) {
      modelsText.value = currentModels.value.join(',')
    }
  }
}

/** 「填入默认选项」的模型映射模板（模板基线 + 常量示例）。 */
const onFieldSet = (key: string, value: unknown) => {
  form[key] = value
}

/** 行数据 → 弹窗初始值：密钥空（留空 = 保持），类型附加按 spec 现值回填。 */
const prefill = (row: ChannelItem): Record<string, unknown> => {
  const model: Record<string, unknown> = { key: '' }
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

/** 打开弹窗并按行回填（父级不接触内部状态）。模型映射 · RPM · 代理的
 *  预填源是批次主表（提交表单原样），spec 冻结值兜底（老路径无主表）。 */
const open = (row: ChannelItem) => {
  channelId.value = row.id
  channelName.value = row.name || row.label
  poolName.value = row.pool_name || `#${row.pool_id}`
  templateName.value = row.template_name || `#${row.template_id ?? ''}`
  labelText.value = row.label
  group.value = row.group
  currentModels.value = splitModels(row.models)
  if (currentModels.value.length === 0 && row.supply_config?.models) {
    currentModels.value = splitModels(row.supply_config.models)
  }
  modelCandidates.value = [...currentModels.value]
  modelRange.value = [...currentModels.value]
  modelsText.value = currentModels.value.join(',')
  type.value = row.type
  Object.assign(form, prefill(row))
  // 模型映射（双角色）：批次主表预填优先，spec 冻结值兜底
  modelMapping.value = row.supply_config?.model_mapping || row.edit_extra?.model_mapping || ''
  void loadTemplateBaseline(row.template_id)
  // 出口代理/RPM：批次主表预填优先，spec 冻结值兜底（edit_setting 空 = 未配置）
  const cfg = row.supply_config
  relay.proxy = cfg?.proxy || row.edit_setting?.proxy || ''
  relay.rpmEnabled = !!(cfg?.rpm_limit || row.edit_setting?.rpm_limit)
  relay.rpmLimit = cfg?.rpm_limit || row.edit_setting?.rpm_limit || 0
  relay.rpmRamp = cfg?.rpm_ramp_minutes || row.edit_setting?.rpm_ramp_minutes || 0
  editTab.value = 'basic'
  visible.value = true
}

defineExpose({ open })

// ---- 出口代理与 RPM（双角色）：主表预填，随保存下发 ----
const relay = reactive({ proxy: '', rpmEnabled: false, rpmLimit: 0, rpmRamp: 0 })

/** 模型的下发口径：与现值相同 = 不动（缺省，服务端保留 spec 冻结值）；
 *  不同才送出（多选串或自由编辑串）。 */
const rangeOpts = (): { models?: string } => {
  if (modelCandidates.value.length) {
    return sameModels(modelRange.value, currentModels.value) ? {} : { models: modelRange.value.join(',') }
  }
  const text = modelsText.value.trim()
  if (!text) return {}
  return sameModels(splitModels(text), currentModels.value) ? {} : { models: text }
}

// 保存（模型、密钥、类型附加、模型映射、代理与 RPM）
const runKey = async() => {
  loading.value = true
  try {
    const extra = buildExtra(editFields.value, form) ?? {}
    // 模型映射双角色都随表单下发（服务端：表单值优先、空串清除）；
    // 其余基线键不携带——服务端按「缺的保留」维持 spec 冻结值
    extra.model_mapping = modelMapping.value.trim()
    await setChannelKey(channelId.value, String(form.key ?? ''), extra, {
      ...rangeOpts(),
      proxy: relay.proxy.trim(),
      rpm_limit: relay.rpmEnabled ? relay.rpmLimit : 0,
      rpm_ramp_minutes: relay.rpmEnabled ? relay.rpmRamp : 0
    })
    ElMessage.success(t('nasub.channels.keyOk'))
    visible.value = false
    emit('saved')
  } finally {
    loading.value = false
  }
}

const keyRun = async() => {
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
  // JSON 字段的闸门（与上号页、模板弹窗同一道）：编辑器是所见即所存的，
  // 写坏的文本就留在表单里——保存前逐个校验，不合法就切到「路由与映射」
  // 带到它面前，不拿坏值去请求
  const routing = () => { editTab.value = 'routing' }
  const jsonFields = [
    { field: 'modelMapping', value: modelMapping.value, name: t('nasub.upload.modelMapping'),
      example: MAPPING_EXAMPLE, mapping: true, reveal: routing },
    ...providerJsonFields(editFields.value, form, labelKey => t(labelKey)).map(f => ({ ...f, reveal: routing }))
  ]
  if (!await guardJsonFields(jsonFields)) return
  void runKey()
}
</script>

<style lang="scss" scoped>
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
.group-tag { margin-left: 8px; }
.rate-context { margin-bottom: 12px; }

// Vertex JSON 凭据坏了哪一段：就地红框 + 行内报错（与上号页同一套）
.key-json-error {
  margin: 6px 0 0;
  color: var(--el-color-danger);
  font-size: 12px;
  line-height: 1.4;
}

.key-textarea-invalid {
  :deep(.el-textarea__inner) {
    box-shadow: 0 0 0 1px var(--el-color-danger) inset;
  }
}

// 修改弹窗（渠道模板弹窗同款结构）：顶部只读身份区标准横向布局，
// 配置主体在 Tabs 里
.edit-tabs {
  width: 100%;
  margin-top: 4px;
}
</style>
