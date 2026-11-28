<template>
  <el-dialog
    :model-value="visible"
    :title="$t('nasub.channels.keyTitle')"
    width="880px"
    top="6vh"
    :close-on-click-modal="false"
    class="edit-dialog"
    @update:model-value="emit('update:visible', $event)"
  >
    <div class="form-hint rate-context">{{ channelName }}</div>
    <el-form label-width="auto" @submit.prevent>
      <!-- Tab 分区对齐渠道模板表单：基础配置（只读身份 + 密钥）/
           路由与映射（类型附加 + 模型映射）/ 测试与运维（代理 RPM +
           管理员高级覆盖） -->
      <el-tabs v-model="editTab" class="edit-tabs">
        <!-- 基础配置：站点/模板/标识/类型只读（渠道不可改名改模板），
             可用模型范围可改（与上号同一份模板清单勾选，服务端按模板校验），
             密钥可改（留空 = 保持现有凭据）；模板拉取不到时回退只读展示 -->
        <el-tab-pane :label="$t('nasub.templates.tabBasic')" name="basic">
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
            <ModelRangePanel
              v-if="canEditRange"
              v-model:selected="modelRange"
              :models="templateModels"
            />
            <template v-else>
              <el-input :model-value="models" type="textarea" :rows="2" readonly />
              <div class="form-hint">{{ $t('nasub.channels.modelsFromTemplate') }}</div>
            </template>
            <div v-if="canEditRange" class="form-hint">{{ $t('nasub.channels.modelsRangeHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.channels.key')">
            <el-input
              v-model="form.key"
              type="textarea"
              :rows="3"
              :placeholder="$t('nasub.channels.keyPlaceholder')"
            />
            <div class="form-hint">{{ $t('nasub.channels.keyHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 路由与映射：类型附加配置（随类型 schema）+ 模型映射（双角色
             可改，spec 冻结值回填，「填入默认选项」恢复模板基线） -->
        <el-tab-pane :label="$t('nasub.templates.tabRouting')" name="routing">
          <ProviderFields
            v-if="editFields.length > 0"
            :fields="editFields"
            :model="form"
            :template-other="templateOther"
            @set="onFieldSet"
          />
          <el-form-item :label="$t('nasub.upload.modelMapping')">
            <CodeJsonEditor
              v-model="modelMapping"
              :rows="4"
              :templates="mmDefaults"
            />
            <div class="form-hint">{{ $t('nasub.channels.editClearHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 测试与运维：出口代理与 RPM（双角色）+ 高级覆盖（仅管理员）：
             渠道级覆盖模板基线——出现的字段随本次修改下发（留空保存即
             清除该覆盖），改的是这条渠道自己的 spec 快照。 -->
        <el-tab-pane :label="$t('nasub.templates.tabOps')" name="ops">
          <el-form-item :label="$t('nasub.upload.proxyLabel')">
            <el-input v-model="relay.proxy" :placeholder="$t('nasub.channels.relayProxyPh')" clearable />
            <div class="form-hint">{{ $t('nasub.channels.relayProxyHint') }}</div>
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

          <template v-if="props.admin">
            <el-divider content-position="left">{{ $t('nasub.templates.advancedTitle') }}</el-divider>
            <el-form-item :label="$t('nasub.templates.autoBan')">
              <el-switch v-model="adv.autoBan" />
              <div class="form-hint">{{ $t('nasub.templates.autoBanHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('nasub.templates.tag')">
              <el-input v-model="adv.tag" maxlength="64" />
              <div class="form-hint">{{ $t('nasub.channels.editClearHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('nasub.templates.statusCodeMapping')">
              <CodeJsonEditor
                v-model="adv.statusCodeMapping"
                :rows="4"
                :templates="scmTemplates"
              />
              <div class="form-hint">{{ $t('nasub.channels.editClearHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('nasub.templates.paramOverride')">
              <CodeJsonEditor v-model="adv.paramOverride" :rows="4" />
              <div class="form-hint">{{ $t('nasub.channels.editClearHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('nasub.templates.headerOverride')">
              <CodeJsonEditor
                v-model="adv.headerOverride"
                :rows="4"
                :templates="hoTemplates"
              />
              <div class="form-hint">{{ $t('nasub.channels.editClearHint') }}</div>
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

  <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProviderFields from '@/components/nasub/ProviderFields.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ModelRangePanel from '@/components/nasub/ModelRangePanel.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import {
  buildExtra, channelTypeOf, type ProviderField
} from '@/constants/nasubChannelTypes'
import {
  listChannelTypes, setChannelKey, type ChannelItem, type ChannelTypeView
} from '@/api/nasub'

/**
 * 修改渠道弹窗（原 ChannelsPanel 的 keyDlg 抽出，后台与工作台共用）：
 * 站点/模板/标识/类型只读（渠道不可改名改模板），可用模型范围可改
 * （上号的模板清单勾选，服务端按同一把 pickModels 校验），密钥与上号
 * 时填的类型附加配置可改；留空的密钥保持现有凭据。远端全部投放同步
 * 替换；密钥不落库（新密钥随保存推送到全部投放站点）。模型映射双角色可改（初始值 = spec 冻结值，
 * 「填入默认选项」恢复模板基线）；管理员另带其余高级基线覆盖（键感知
 * 合并），供应商只带动态字段与模型映射——服务端角色即规则。
 */
const props = withDefaults(defineProps<{
  /** 弹窗显隐（v-model:visible） */
  visible?: boolean
  /** 管理员形态：带高级基线覆盖（供应商端服务端会强制忽略） */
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
// 可用模型范围（可改）：templateModels 是模板的全量清单（勾选项来源，
// 拉取不到则回退只读展示）；modelRange 为 null = 全选口径（模板全量）；
// currentModels 是渠道现值（回填基准与「改动才下发」的比较对象）。
const templateModels = ref<string[]>([])
const modelRange = ref<string[] | null>(null)
const currentModels = ref<string[]>([])
const canEditRange = computed(() => templateModels.value.length > 0)
const type = ref(0)
const loading = ref(false)
const form = reactive<Record<string, unknown>>({ key: '' })
const editTab = ref('basic')

const typeName = (id: number) => channelTypeOf(id).name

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

// ---- 高级选项（仅管理员）：spec 冻结值的本地编辑态 ----
const adv = reactive(blankAdv())

// ---- 模型映射（双角色）与模板基线（「填入默认选项」数据源） ----
const modelMapping = ref('')
const mmDefaults = ref<{ label: string; value: string }[]>([])
/** 模板当前配置的 Vertex 部署区域基线（部署区域「填入默认选项」用）。 */
const templateOther = ref('')
const typeCache = ref<ChannelTypeView[]>([])

/** 打开弹窗时按渠道的模板拉一次基线：模型清单与映射/区域基线供「填入
 *  默认选项」；拉取失败只是没有按钮且模型范围回退只读，不阻塞编辑。 */
async function loadTemplateBaseline(templateId?: number) {
  mmDefaults.value = []
  templateOther.value = ''
  templateModels.value = []
  if (!templateId) return
  try {
    if (typeCache.value.length === 0) {
      const res = await listChannelTypes()
      typeCache.value = ((res.data ?? []) as unknown as ChannelTypeView[])
    }
    const tpl = typeCache.value.find(tp => tp.template_id === templateId)
    const mm = tpl?.model_mapping?.trim() ?? ''
    // 「填入默认选项」= 模板基线（有配置才有）+「填入示例」恒在（与上传
    // 页/添加供货同口径）
    const list: { label: string; value: string }[] = []
    if (mm) list.push({ label: t('nasub.upload.vxFillDefault'), value: mm })
    list.push({ label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' })
    mmDefaults.value = list
    templateOther.value = tpl?.other?.trim() ?? ''
    // 可用模型范围的勾选项 = 模板全量；现值即模板全量时取全选口径（null），
    // 否则按渠道现值回填子集（模板已不再提供的模型保留为选中项，不动则不下发）
    templateModels.value = tpl ? splitModels(tpl.models) : []
    modelRange.value = canEditRange.value && currentModels.value.length > 0 &&
      !sameModels(currentModels.value, templateModels.value)
      ? [...currentModels.value]
      : null
  } catch { /* 基线拉不到就没有按钮 */ }
}

// 编辑器的一键模板（new-api 同款示例；script 常量避免模板属性转义问题）
const scmTemplates = [{ label: t('nasub.templates.scmTemplate'), value: '{"400":"500","429":"503"}' }]
const hoTemplates = [{ label: t('nasub.templates.hoTemplate'), value: '{"X-Api-Key":"{api_key}"}' }]

function blankAdv() {
  return {
    autoBan: true, tag: '',
    statusCodeMapping: '', paramOverride: '', headerOverride: ''
  }
}

// ---- 出口代理与 RPM（双角色）：渠道自己的 relay 出口，回填现值 ----
const relay = reactive({ proxy: '', rpmEnabled: false, rpmLimit: 0, rpmRamp: 0 })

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
  currentModels.value = splitModels(row.models)
  type.value = row.type
  Object.assign(form, prefill(row))
  // 模型映射（双角色）：spec 冻结值回填（供应商端 edit_extra 现在带它）
  modelMapping.value = row.edit_extra?.model_mapping || ''
  void loadTemplateBaseline(row.template_id)
  // 高级选项（管理员）：spec 冻结值回填——基线字段（供应商端
  // edit_extra 不带这些，adv 保持默认且不会被提交）
  Object.assign(adv, blankAdv(), {
    autoBan: row.edit_extra?.auto_ban == null ? true : row.edit_extra.auto_ban === 1,
    tag: row.edit_extra?.tag || '',
    statusCodeMapping: row.edit_extra?.status_code_mapping || '',
    paramOverride: row.edit_extra?.param_override || '',
    headerOverride: row.edit_extra?.header_override || ''
  })
  // 出口代理/RPM：spec 冻结值回填（edit_setting 为空 = 未配置，从零起步）
  relay.proxy = row.edit_setting?.proxy || ''
  relay.rpmEnabled = !!row.edit_setting?.rpm_limit
  relay.rpmLimit = row.edit_setting?.rpm_limit || 0
  relay.rpmRamp = row.edit_setting?.rpm_ramp_minutes || 0
  editTab.value = 'basic'
  visible.value = true
}

defineExpose({ open })

// ---- proof（channel.save）：管理员二验；供应商免（被拒时回退补验） ----
const { proof, withProof, proofRun } = useProof('channel.save')

/** 可用模型范围的下发口径：勾选与现值相同 = 不动（缺省，服务端保留
 *  spec 冻结值）；不同才送出（全选口径显式送模板全量，模板新增的模型
 *  随之带入；服务端按同一把 pickModels 校验）。 */
const rangeOpts = (): { models?: string } => {
  if (!canEditRange.value) return {}
  const wanted = modelRange.value === null ? templateModels.value : modelRange.value
  return sameModels(wanted, currentModels.value) ? {} : { models: wanted.join(',') }
}

// 保存（模型范围、密钥、附加配置与管理员高级覆盖）
const runKey = async(token: string) => {
  loading.value = true
  try {
    const extra = buildExtra(editFields.value, form) ?? {}
    // 模型映射双角色都随表单下发（服务端：表单值优先、空串清除）
    extra.model_mapping = modelMapping.value.trim()
    if (props.admin) {
      // 管理员表单带其余全量基线键：服务端「出现的替换、空串清除、缺的保留」
      extra.status_code_mapping = String(adv.statusCodeMapping).trim()
      extra.param_override = String(adv.paramOverride).trim()
      extra.header_override = String(adv.headerOverride).trim()
      extra.auto_ban = adv.autoBan ? 1 : 0
      extra.tag = String(adv.tag).trim()
    }
    await setChannelKey(channelId.value, String(form.key ?? ''), extra, token, {
      ...rangeOpts(),
      proxy: relay.proxy.trim(),
      rpm_limit: relay.rpmEnabled ? relay.rpmLimit : 0,
      rpm_ramp_minutes: relay.rpmEnabled ? relay.rpmRamp : 0
    })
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
  // 高级覆盖的 JSON 由编辑器就地校验（不合法不会回传），直接进 proof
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

// 修改弹窗（Tab 分区，对齐渠道模板表单）：字段保持标准横向布局
// （label 在左、控件在右）
.edit-tabs {
  width: 100%;
}
</style>

<style lang="scss">
// 弹窗落在本组件作用域外，body 限高走全局类（类名唯一）：公共字段与
// 三个 Tab 的内容再长也只在弹窗内滚动，footer（取消/确定）恒在视口内
.edit-dialog .el-dialog__body {
  max-height: 66vh;
  overflow: auto;
}
</style>
