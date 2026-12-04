<template>
  <el-dialog
    :model-value="visible"
    :title="$t('nasub.channels.addTitle')"
    width="880px"
    top="6vh"
    :close-on-click-modal="false"
    class="supply-dialog"
    @update:model-value="emit('update:visible', $event)"
  >
    <el-form label-width="auto" @submit.prevent>
      <el-form-item :label="$t('nasub.channels.pool')" required>
        <el-select v-model="form.poolId" style="width: 100%" @change="onPoolChange">
          <el-option
            v-for="p in poolOptions"
            :key="p.id"
            :value="p.id"
            :label="poolLabel(p)"
            :disabled="!p.accept_new || p.enabled === false"
          />
        </el-select>
      </el-form-item>
      <el-form-item :label="$t('nasub.channels.template')" required>
        <el-select v-model="form.templateId" style="width: 100%" :disabled="!form.poolId" @change="onTemplateChange">
          <el-option-group v-for="g in templateGroups" :key="g.label" :label="g.label">
            <el-option
              v-for="tp in g.items"
              :key="tp.template_id"
              :label="tp.template_name"
              :value="tp.template_id"
            />
          </el-option-group>
        </el-select>
        <div v-if="form.poolId && poolTemplates.length === 0" class="form-hint">
          {{ $t('nasub.channels.noTemplates') }}
        </div>
      </el-form-item>


      <!-- 添加供货主体：Tab 分区对齐渠道模板表单；字段逻辑与 /portal/upload
           同一套（标识必填批次文案 / 密钥自动识别多行 / 模型范围 / 映射
           基线+示例 / RPM / 代理） -->
      <el-tabs v-if="form.templateId > 0" v-model="addTab" class="add-tabs">
        <!-- 基础配置：标识（批次身份，必填）+ 密钥（自动识别）+ 类型附加字段 -->
        <el-tab-pane :label="$t('nasub.templates.tabBasic')" name="basic">
          <el-form-item
            :label="$t('nasub.channels.label')"
            required
            :error="labelTouched && !labelOk ? t('nasub.upload.labelRequired') : ''"
          >
            <el-input
              v-model="form.label"
              maxlength="40"
              :placeholder="$t('nasub.upload.labelPh')"
              @update:model-value="labelTouched = true"
            />
            <div class="form-hint">{{ $t('nasub.upload.labelHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.channels.key')" required>
            <ChannelKeyInput
              v-model:content="form.key"
              v-model:mode="form.mode"
              batch-only
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-hint="currentType.keyHintKey ? t(currentType.keyHintKey) : ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="keySingleLine"
            />
          </el-form-item>
          <!-- 渠道地址：随模板下发的类型只显示提示（防供应商把渠道指向自己
               的主机，要改地址去模板管理里改）；Azure 这类 endpoint 逐资源
               不同的类型走 ProviderFields 的 base_url 字段，随密钥填 -->
          <el-form-item v-if="!hasChannelBaseUrl" :label="$t('nasub.channels.baseUrl')">
            <div class="form-hint">{{ $t('nasub.channels.baseUrlFromTemplate') }}</div>
          </el-form-item>
          <ProviderFields :fields="channelFields" :model="form" @set="onFieldSet" />
        </el-tab-pane>

        <!-- 路由与映射：模型范围（默认全选口径）+ 模型映射（模板基线带入） -->
        <el-tab-pane :label="$t('nasub.templates.tabRouting')" name="routing">
          <el-form-item :label="$t('nasub.upload.modelRangeTitle')">
            <ModelRangePanel v-model:selected="addRange" :models="templateModels" />
            <div class="form-hint">{{ $t('nasub.upload.modelRangeHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.upload.modelMapping')">
            <CodeJsonEditor v-model="addMapping" :rows="4" :templates="addMmDefaults" />
            <div class="form-hint">
              {{ addMmDefaults.length > 1
                ? $t('nasub.upload.modelMappingHintBaseline')
                : $t('nasub.upload.modelMappingHint') }}
            </div>
          </el-form-item>
        </el-tab-pane>

        <!-- 测试与运维：RPM 保护 + 出口代理（模板基线带入；1 行 = 全批
             共用，多行 = 与密钥逐行对应） -->
        <el-tab-pane :label="$t('nasub.templates.tabOps')" name="ops">
          <el-form-item :label="$t('nasub.upload.rpmEnable')">
            <el-switch v-model="addRpm.enabled" />
          </el-form-item>
          <template v-if="addRpm.enabled">
            <el-form-item :label="$t('nasub.upload.rpmCap')">
              <el-input-number v-model="addRpm.limit" :min="0" :max="1000000" :step="100" controls-position="right" />
              <div class="form-hint">{{ $t('nasub.upload.rpmCapHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('nasub.upload.rpmRamp')">
              <el-input-number v-model="addRpm.ramp" :min="0" :max="60" :step="1" controls-position="right" />
              <div class="form-hint">{{ $t('nasub.upload.rpmRampHint') }}</div>
            </el-form-item>
          </template>
          <el-form-item :label="$t('nasub.upload.proxyLabel')">
            <div class="proxy-toolbar">
              <el-button link type="primary" size="small" @click="addProxy = PROXY_EXAMPLE">
                {{ $t('nasub.upload.fillExample') }}
              </el-button>
            </div>
            <el-input v-model="addProxy" type="textarea" :rows="2" :placeholder="$t('nasub.upload.proxyPh')" />
            <div class="form-hint">{{ $t('nasub.upload.proxyHint') }}</div>
          </el-form-item>
        </el-tab-pane>
      </el-tabs>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :disabled="!ready" :loading="saving" @click="save">
        {{ $t('common.dialogConfirm') }}
      </el-button>
    </template>
  </el-dialog>

  <!-- proof 弹窗（channel.save）：会话窗口内复用 -->
  <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import ChannelKeyInput from '@/components/nasub/ChannelKeyInput.vue'
import ModelRangePanel from '@/components/nasub/ModelRangePanel.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ProviderFields from '@/components/nasub/ProviderFields.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import {
  autoMode, buildUploadPayload, scanKeys, vertexJsonBadAt, type UploadMode
} from '@/constants/channelKeyMode'
import {
  blankProviderModel, buildExtra, channelTypeOf, providerFieldsReady, type ProviderField
} from '@/constants/nasubChannelTypes'
import { addChannel, listChannelTypes, listPoolNames, type ChannelTypeView } from '@/api/nasub'

/**
 * 添加供货弹窗（/portal/channels 与后台渠道管理共用，逻辑与 /portal/upload
 * 同一套）：标识必填批次文案、密钥自动识别多行（ChannelKeyInput batch-only）、
 * 模型范围（全选口径）、模型映射（模板基线 + 填入示例）、RPM、出口代理
 * （模板基线 + 行数校验）。Tab 分区对齐渠道模板表单。表单字段用标准横向
 * 布局（label 在左），与渠道模板表单一致。
 */
const props = withDefaults(defineProps<{
  /** 弹窗显隐（v-model:visible） */
  visible?: boolean
  /** 管理员形态：保存必须过 proof（channel.save）；供应商免（被拒回退补验） */
  admin?: boolean
}>(), { visible: false, admin: false })

const emit = defineEmits<{
  'update:visible': [value: boolean]
  /** 保存成功（父级刷新列表） */
  saved: []
}>()

const { t } = useI18n()

const visible = computed({
  get: () => props.visible,
  set: v => emit('update:visible', v)
})

// ---- 数据源：站点与模板清单（每次打开都重拉：渠道管理页被 keep-alive
//      缓存，弹窗组件跟着长存；单次缓存的旧清单会让「建站 → 立即上号」
//      看不到新站点。失败保留上次清单降级，重开弹窗即重试） ────────
const types = ref<ChannelTypeView[]>([])
const poolNames = ref<Map<number, { name: string; accept_new: boolean; enabled?: boolean }>>(new Map())

async function ensureLoaded() {
  const [typesRes, poolsRes] = await Promise.all([listChannelTypes(), listPoolNames()])
  types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
  poolNames.value = new Map(
    (((poolsRes as unknown as { data: { id: number; name: string; accept_new: boolean; enabled?: boolean }[] }).data) ?? [])
      .map(p => [p.id, { name: p.name, accept_new: p.accept_new, enabled: p.enabled }] as const)
  )
}

// ---- 表单状态 ──────────────────────────────────────────────────
const saving = ref(false)
const form = reactive(blank())

/** 固定键之外是随供应商类型变化的动态键（索引签名），由 schema 初始化/重置。 */
interface SupplyFormModel {
  poolId: number
  templateId: number
  label: string
  key: string
  mode: UploadMode
  [dynamicKey: string]: unknown
}

function blank(): SupplyFormModel {
  return { poolId: 0, templateId: 0, label: '', key: '', mode: 'single' }
}


const addTab = ref('basic')
const labelTouched = ref(false)
const labelOk = computed(() => form.label.trim() !== '')
const addRange = ref<string[] | null>(null)
const addMapping = ref('')
const addRpm = reactive({ enabled: false, limit: 1000, ramp: 5 })
const PROXY_EXAMPLE = 'socks5://127.0.0.1:1080'
const addProxy = ref('')

// ---- 站点 / 模板候选（与模板表单同口径：只列启用的） ──────────────
const poolOptions = computed(() => {
  const ids = [...new Set(types.value.map(tp => tp.pool_id))]
  return ids.map(id => ({
    id,
    name: poolNames.value.get(id)?.name ?? '',
    accept_new: poolNames.value.get(id)?.accept_new ?? false,
    enabled: poolNames.value.get(id)?.enabled
  }))
})

/** 站点下拉标签：停收/停用带后缀说明（与模板表单同口径）。 */
function poolLabel(p: { id: number; name: string; accept_new: boolean; enabled?: boolean }): string {
  const base = p.name ? `${p.name} (#${p.id})` : `#${p.id}`
  if (!p.accept_new) return `${base} ${t('nasub.templates.poolStopped')}`
  if (p.enabled === false) return `${base} ${t('nasub.templates.poolDisabled')}`
  return base
}

const poolTemplates = computed(() =>
  form.poolId ? types.value.filter(tp => tp.pool_id === form.poolId) : [])

/** 模板按渠道类型分组（同 new-api 供应商选择器的分类观感）。 */
const templateGroups = computed(() => {
  const groups = new Map<number, ChannelTypeView[]>()
  for (const tp of poolTemplates.value) {
    if (!groups.has(tp.type)) groups.set(tp.type, [])
    groups.get(tp.type)!.push(tp)
  }
  return [...groups.entries()].map(([type, items]) => ({ label: channelTypeOf(type).name, items }))
})

const currentTemplate = computed(() =>
  types.value.find(tp => tp.template_id === form.templateId))

const templateModels = computed(() =>
  (currentTemplate.value?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const currentType = computed(() => channelTypeOf(currentTemplate.value?.type ?? 0))

const channelFields = computed<ProviderField[]>(() => {
  const fields = currentType.value.fields
  // 模板已提供区域/版本（extra.other 基线，服务端按「请求值优先」合并）：
  // Vertex 部署地区 / Azure API 版本从必填降为选填。
  if (currentTemplate.value?.other) {
    return fields.map(f => (f.key === 'other' && f.required ? { ...f, required: false } : f))
  }
  return fields
})

/** 该类型的地址是否随密钥走（Azure 的 base_url 字段）：是则不再显示
 *  「地址随模板」的静态提示，地址输入由 ProviderFields 渲染。 */
const hasChannelBaseUrl = computed(() => channelFields.value.some(f => f.target === 'base_url'))

const condMet = (c?: { key: string; equals: string }) =>
  !!c && form[c.key] === c.equals

const singleOnly = computed(() => condMet(currentType.value.singleOnlyWhen))
const keySingleLine = computed(() => condMet(currentType.value.keySingleLineWhen))
const vertexJsonMode = computed(() => currentType.value.id === 41 && form.vertexKeyType !== 'api_key')

// 密钥模式由页面按内容自动识别（批量页无分段控件）
watch([() => form.key, singleOnly, vertexJsonMode], () => {
  form.mode = autoMode(form.key, { singleOnly: singleOnly.value, vertexJson: vertexJsonMode.value })
})

const onFieldSet = (key: string, value: unknown) => {
  form[key] = value
}

// ---- 高级项（换模板按新基线重置；与上传页同一口径） ────────────────
const addMmDefaults = computed(() => {
  const base = currentTemplate.value?.model_mapping?.trim() ?? ''
  const list: { label: string; value: string }[] = []
  if (base) list.push({ label: t('nasub.upload.vxFillDefault'), value: base })
  list.push({ label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' })
  return list
})

watch(() => form.templateId, () => {
  addRange.value = null
  addMapping.value = currentTemplate.value?.model_mapping?.trim() ?? ''
  addRpm.enabled = false
  addRpm.limit = 1000
  addRpm.ramp = 5
  addProxy.value = currentTemplate.value?.proxy?.trim() ?? ''
})

const onPoolChange = () => {
  form.templateId = poolTemplates.value[0]?.template_id ?? 0
  onTemplateChange()
}

function onTemplateChange() {
  Object.assign(form, blankProviderModel(channelFields.value))
  form.mode = 'single'
}

const addProxyLines = computed(() =>
  addProxy.value.split(/\r?\n/).map(s => s.trim()).filter(Boolean))
const addKeyCount = computed(() => {
  if (!form.key.trim()) return 0
  if (vertexJsonMode.value) {
    let n = 0
    for (const line of form.key.split(/\r?\n/)) {
      const s = line.trim()
      if (!s) continue
      try { JSON.parse(s); n++ } catch { /* 半截输入不计 */ }
    }
    return n
  }
  return scanKeys(form.key).count
})
const addProxyMismatch = computed(() =>
  addProxyLines.value.length > 1 && addKeyCount.value > 0 && addProxyLines.value.length !== addKeyCount.value)

// 标识必填（批次身份）：没填禁用保存并标红
const ready = computed(() =>
  form.poolId > 0 && form.templateId > 0 &&
  labelOk.value &&
  form.key.trim() !== '' &&
  providerFieldsReady(channelFields.value, form))

// ---- 打开：重置表单并预选第一个可用站点 ────────────────────────────
watch(visible, async v => {
  if (!v) return
  form.poolId = 0
  form.templateId = 0
  form.label = ''
  form.key = ''
  form.mode = 'single'
  labelTouched.value = false
  addTab.value = 'basic'
  addRange.value = null
  addMapping.value = ''
  addRpm.enabled = false
  addRpm.limit = 1000
  addRpm.ramp = 5
  addProxy.value = ''
  try {
    await ensureLoaded()
    const first = poolOptions.value.find(p => p.accept_new && p.enabled !== false)
    if (first) {
      form.poolId = first.id
      onPoolChange()
    }
  } catch { /* 数据拉取失败：下拉为空，重开弹窗重试 */ }
})

// ---- proof（channel.save）：管理员二验；供应商免（被拒时回退补验） ----
const { proof, withProof, proofRun } = useProof('channel.save')

/** 载荷与 /portal/upload 同一个构建器：模型范围子集、映射、代理、RPM
 *  随表单走（全选口径不带 models，服务端取模板全量）。 */
function buildPayload(): Record<string, unknown> {
  const extra = buildExtra(channelFields.value, form) ?? {}
  if (addMapping.value.trim()) extra.model_mapping = addMapping.value.trim()
  const payload = buildUploadPayload({
    templateId: form.templateId,
    label: form.label,
    key: form.key,
    mode: form.mode,
    models: addRange.value === null
      ? undefined
      : templateModels.value.filter(x => addRange.value!.includes(x)).join(','),
    proxy: addProxy.value,
    rpm_limit: addRpm.enabled ? addRpm.limit : 0,
    rpm_ramp_minutes: addRpm.enabled ? addRpm.ramp : 0,
    extra
  })
  return payload
}

const runSave = async(token: string) => {
  saving.value = true
  try {
    const res = await addChannel(buildPayload(), token)
    const data = (res.data ?? {}) as { ids: number[]; deduped?: number }
    const deduped = data.deduped ?? 0
    ElMessage.success(deduped > 0
      ? t('nasub.channels.addOkDedup', { count: data.ids.length, deduped })
      : t('nasub.channels.addOk', { count: data.ids.length }))
    visible.value = false
    emit('saved')
  } catch(e) {
    // 后端固定拒答文本是数据不是文案：用 useProof 的共享常量匹配（与修改弹窗同源）
    if (!props.admin && String((e as Error)?.message || '').includes(PROOF_REJECTED)) {
      withProof(retryToken => void runSave(retryToken))
      return
    }
    throw e
  } finally {
    saving.value = false
  }
}

const save = () => {
  // 代理行数与密钥不一致：弹窗拦截，不发请求（行内提示已撤，弹窗是唯一反馈）
  if (addProxyMismatch.value) {
    void ElMessageBox.alert(
      t('nasub.upload.proxyMismatch', { proxies: addProxyLines.value.length, keys: addKeyCount.value }),
      t('common.notice'),
      { confirmButtonText: t('common.dialogConfirm'), type: 'warning' }
    )
    return
  }
  // 就地校验先于请求（与上传页同口径）：Vertex JSON 逐段、批量上限 50
  if (vertexJsonMode.value) {
    const bad = vertexJsonBadAt(form.key)
    if (bad > 0) {
      ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: bad }))
      return
    }
  }
  if (form.mode !== 'single' && !vertexJsonMode.value) {
    const { count } = scanKeys(form.key)
    if (count > 50) {
      ElMessage.error(t('nasub.upload.tooMany'))
      return
    }
  }
  if (props.admin) {
    withProof(token => void runSave(token))
  } else {
    void runSave('')
  }
}
</script>

<style lang="scss" scoped>
// Tab 分区对齐渠道模板表单：字段保持标准横向布局（label 在左、控件在右）
.add-tabs {
  width: 100%;
}

.proxy-toolbar {
  display: flex;
  justify-content: flex-end;
  width: 100%;
  margin-bottom: 4px;
}
</style>

<style lang="scss">
// 弹窗落在本组件作用域外，body 限高走全局类（类名唯一）：公共字段与
// Tab 内容再长也只在弹窗内滚动，footer（取消/确定）恒在视口内
.supply-dialog .el-dialog__body {
  max-height: 66vh;
  overflow: auto;
}
</style>
