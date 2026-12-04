<template>
  <el-dialog
    v-model="visible"
    :title="supply ? `${$t('nasub.supplies.editTitle', { label: supply.label })}` : $t('nasub.supplies.editTitle', { label: '' })"
    width="1080px"
    destroy-on-close
    class="supply-edit-dialog"
    @open="prefill"
  >
    <!-- 表单（与上号 UploadPanel 同一张表单：分类 → 分组 → 模型 → 高级选项
         → 密钥）；提交后由后端按所选分组重跑交集匹配，子表渠道三态同步 -->
    <template v-if="!result.visible">
      <div class="edit-hint">{{ $t('nasub.upload.subtitle') }}</div>

      <!-- 左右分栏：左=分类/分组/模型/标识/高级选项，右=类型说明/附加字段/密钥 -->
      <div class="upload-grid">
        <div class="pane">
          <CategoryPicker v-model:type-id="pickedType" :types="types" />
          <div v-if="typeTouched && pickedType === 0" class="form-hint type-required">
            {{ $t('nasub.upload.typeRequired') }}
          </div>

          <div v-if="pickedType > 0" class="scheme-block">
            <div class="scheme-label">
              {{ $t('nasub.upload.groupPicker') }}
              <span class="scheme-required">{{ $t('nasub.upload.requiredMark') }}</span>
            </div>
            <div
              v-if="groups.length > 0"
              class="scheme-row"
              :class="{ 'is-error': groupTouched && pickedGroup === 0 }"
            >
              <button
                v-for="g in groups"
                :key="g.id"
                type="button"
                class="scheme-chip"
                :class="{ 'is-active': g.id === pickedGroup }"
                @click="onPickGroup(g.id)"
              >{{ g.name }}</button>
            </div>
            <div v-else class="form-hint">{{ $t('nasub.upload.groupEmpty') }}</div>
            <div v-if="groupTouched && pickedGroup === 0" class="form-hint scheme-error-hint">
              {{ $t('nasub.upload.groupRequired') }}
            </div>
          </div>

          <el-form-item
            :label="$t('nasub.upload.modelsPicker')"
            class="models-item"
            required
            :error="modelsTouched && pickedModels.length === 0 ? $t('nasub.upload.modelsRequired') : ''"
          >
            <el-select
              v-model="pickedModels"
              multiple
              filterable
              collapse-tags
              collapse-tags-tooltip
              :placeholder="pickedGroup === 0 ? $t('nasub.upload.modelsLockedPh') : $t('nasub.upload.modelsPh')"
              :disabled="pickedType === 0 || pickedGroup === 0"
              @update:model-value="modelsTouched = true"
            >
              <el-option v-for="m in candidateModels" :key="m" :label="m" :value="m" />
            </el-select>
            <div class="form-hint">{{ $t('nasub.upload.modelsHint') }}</div>
          </el-form-item>

          <el-form-item :label="$t('nasub.upload.label')" class="label-item">
            <el-input v-model="label" maxlength="40" :placeholder="$t('nasub.upload.labelPh')" clearable>
              <template #suffix><el-icon><PriceTag /></el-icon></template>
            </el-input>
          </el-form-item>

          <el-collapse v-if="pickedType > 0" class="advanced-collapse">
            <el-collapse-item name="advanced">
              <template #title><span>{{ $t('nasub.upload.advanced') }}</span></template>
              <div class="adv-stack">
                <el-form-item :label="$t('nasub.upload.modelMapping')" class="mm-item">
                  <CodeJsonEditor v-model="modelMapping" :rows="4" :templates="mmDefaults" />
                  <div class="form-hint">{{ $t('nasub.upload.modelMappingHint') }}</div>
                </el-form-item>

                <div class="rpm-block">
                  <div class="rpm-switch-row">
                    <el-switch v-model="rpmEnabled" />
                    <span class="rpm-switch-label">{{ $t('nasub.upload.rpmEnable') }}</span>
                  </div>
                  <template v-if="rpmEnabled">
                    <el-form-item :label="$t('nasub.upload.rpmCap')" class="rpm-item">
                      <el-input-number v-model="rpmLimit" :min="0" :max="1000000" :step="100" controls-position="right" />
                      <span class="form-hint">{{ $t('nasub.upload.rpmCapHint') }}</span>
                    </el-form-item>
                    <el-form-item :label="$t('nasub.upload.rpmRamp')" class="rpm-item">
                      <el-input-number v-model="rpmRamp" :min="0" :max="60" :step="1" controls-position="right" />
                      <span class="form-hint">{{ $t('nasub.upload.rpmRampHint') }}</span>
                    </el-form-item>
                  </template>
                </div>

                <el-form-item :label="$t('nasub.upload.proxyLabel')" class="proxy-item">
                  <el-input v-model="proxyRaw" type="textarea" :rows="2" :placeholder="$t('nasub.upload.proxyPh')" />
                  <div class="form-hint">{{ $t('nasub.supplies.editProxyHint') }}</div>
                </el-form-item>
              </div>
            </el-collapse-item>
          </el-collapse>
        </div>

        <div class="pane">
          <el-alert v-if="typeHint" type="info" :closable="false" class="type-hint">
            <div class="alert-body">{{ typeHint }}</div>
          </el-alert>
          <el-alert v-else type="info" :closable="false" class="type-hint">
            <div class="alert-body">{{ $t('nasub.upload.typeNoUrlHint') }}</div>
          </el-alert>

          <div v-if="channelFields.length > 0" class="provider-fields">
            <ProviderFields :fields="channelFields" :model="providerModel" template-other="" @set="onFieldSet" />
          </div>

          <div class="mode-row">
            <span class="mode-label">{{ activeTab === 'batch' ? $t('nasub.upload.keyListLabel') : $t('nasub.upload.keySingleLabel') }}</span>
            <ChannelKeyInput
              v-if="activeTab === 'batch'"
              v-model:content="keyRaw"
              v-model:multi-key-mode="multiKeyMode"
              mode="multi_to_single"
              batch-only
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-hint="currentType.keyHintKey ? t(currentType.keyHintKey) : ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="singleOnly"
            />
            <ChannelKeyInput
              v-else
              v-model:content="keyRaw"
              mode="single"
              hide-mode
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-hint="currentType.keyHintKey ? t(currentType.keyHintKey) : ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="singleOnly"
            />
            <div class="form-hint">{{ $t('nasub.supplies.editKeyHint') }}</div>
          </div>
        </div>
      </div>

      <div class="submit-row">
        <el-button :disabled="submitting" @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="submitting" :disabled="!ready" @click="submit">
          {{ $t('nasub.supplies.editSubmit') }}
        </el-button>
      </div>
    </template>

    <!-- 结果：三态同步回执（仍匹配=改 / 不再匹配=停用 / 新命中=增） -->
    <template v-else>
      <div class="result-box">
        <el-icon class="result-icon"><CircleCheckFilled /></el-icon>
        <div class="result-main">
          <div class="result-title">
            {{ $t('nasub.supplies.editResult', { updated: result.data?.updated ?? 0, disabled: result.data?.disabled ?? 0, added: result.data?.added ?? 0 }) }}
          </div>
          <div v-if="failed.length > 0" class="result-warn">
            {{ $t('nasub.supplies.editFailed', { n: failed.length }) }}
            <div v-for="m in failed" :key="m.template_id" class="failed-line">{{ m.template_name }}：{{ m.msg }}</div>
          </div>
          <div v-if="(result.data?.pending_pools?.length ?? 0) > 0" class="result-note">
            {{ $t('nasub.supplies.editPending') }}
          </div>
        </div>
      </div>
      <div class="submit-row">
        <el-button type="primary" @click="closeWithRefresh">{{ $t('nasub.supplies.editDone') }}</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CircleCheckFilled, PriceTag } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'

import CategoryPicker from '@/components/nasub/CategoryPicker.vue'
import ChannelKeyInput from '@/components/nasub/ChannelKeyInput.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ProviderFields from '@/components/nasub/ProviderFields.vue'
import { groupOptions, modelsOfGroup, scanKeys, vertexJsonBadAt } from '@/constants/channelKeyMode'
import { blankProviderModel, buildExtra, channelTypeOf, providerFieldsReady } from '@/constants/nasubChannelTypes'
import {
  listChannelTypes, updateSupply,
  type ChannelMatchOutcome, type ChannelTypeView, type SupplyRow, type SupplyUpdateResult
} from '@/api/nasub'

/**
 * 批次修改弹窗（管理端「渠道管理」主表页的「修改」）：与上号 UploadPanel
 * 同一张表单（分类 → 分组 → 模型 → 高级选项 → 密钥），按主表行回填（密钥
 * 不落库所以恒为空）。提交由后端按所选分组重跑交集匹配并三态同步子表渠道：
 * 仍匹配的原位改（新配置随推送下发）、不再匹配的停用（意图先行，worker
 * 收敛远端）、新命中的新建并同步推送（需密钥）。结果卡回执三态数量。
 */
const props = defineProps<{ visible: boolean; supply: SupplyRow | null }>()
const emit = defineEmits<{ 'update:visible': [value: boolean]; changed: [] }>()

const { t } = useI18n()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
  if (v) void prefill()
})
// 初始就以 visible 挂载（el-dialog 的 open 事件在无过渡环境不可靠）
onMounted(() => {
  if (visible.value) void prefill()
})

// ---- 可选分类/分组（各取一次，失败可重试） ----
const types = ref<ChannelTypeView[]>([])

async function loadOnce() {
  if (types.value.length > 0) return
  try {
    const typesRes = await listChannelTypes()
    types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
  } catch { /* 拦截器已报错：分组/模型下拉为空，提交会被就地校验拦住 */ }
}

// ---- 表单状态（回填自主表行） ----
const pickedType = ref(0)
const typeTouched = ref(true)
const pickedGroup = ref(0)
const groupTouched = ref(true)
const pickedModels = ref<string[]>([])
const modelsTouched = ref(true)
const providerModel = reactive<Record<string, unknown>>({})
const activeTab = ref<'batch' | 'single'>('single')
const multiKeyMode = ref('random')
const keyRaw = ref('')
const modelMapping = ref('')
const rpmEnabled = ref(false)
const rpmLimit = ref(1000)
const rpmRamp = ref(5)
const proxyRaw = ref('')
const submitting = ref(false)

// 回填期间压住级联重置（pickedType/pickedGroup 的 watch 会清空下游字段）
const restoring = ref(false)

const mode = computed(() => (activeTab.value === 'batch' ? 'multi_to_single' : 'single'))
const groups = computed(() => groupOptions(types.value, pickedType.value))
const candidateModels = computed(() => modelsOfGroup(types.value, pickedType.value, pickedGroup.value))
const currentType = computed(() => channelTypeOf(pickedType.value))
const isVertex = computed(() => currentType.value.id === 41)
const vertexApiKeyMode = computed(() => isVertex.value && providerModel.vertexKeyType === 'api_key')
const vertexJsonMode = computed(() => isVertex.value && !vertexApiKeyMode.value)
// Codex 只收单个（后端 typeCodex 同款红线）；Vertex API 密钥模式同样强制单个
const singleOnly = computed(() => vertexApiKeyMode.value || pickedType.value === 57)
const channelFields = computed(() => currentType.value.fields)
const typeHint = computed(() => (currentType.value.keyHintKey ? t(currentType.value.keyHintKey) : ''))

watch(singleOnly, only => {
  if (only && activeTab.value === 'batch') activeTab.value = 'single'
})
watch(activeTab, () => { keyRaw.value = '' })

watch(pickedType, () => {
  if (restoring.value) return
  typeTouched.value = true
  pickedGroup.value = 0
  pickedModels.value = []
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  keyRaw.value = ''
  modelMapping.value = ''
})

watch(pickedGroup, () => {
  if (restoring.value) return
  pickedModels.value = []
  modelsTouched.value = true
})

function onPickGroup(id: number) {
  groupTouched.value = true
  pickedGroup.value = id
}

function onFieldSet(key: string, value: unknown) {
  providerModel[key] = value
}

const mmDefaults = computed(() => [
  { label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' }
])

/** 按主表行回填表单（密钥不落库，恒为空）。restoring 压住 pickedType/
 *  pickedGroup 的级联重置——watcher 是 pre-flush 异步的，必须等 nextTick
 *  冲刷完再放行。 */
async function prefill() {
  void loadOnce()
  const s = props.supply
  if (!s) return
  restoring.value = true
  pickedType.value = s.type
  pickedGroup.value = s.group_id || 0
  pickedModels.value = (s.models || '').split(',').map(x => x.trim()).filter(Boolean)
  label.value = s.label
  activeTab.value = s.mode === 'multi_to_single' ? 'batch' : 'single'
  multiKeyMode.value = s.multi_key_mode || 'random'
  keyRaw.value = ''
  const ex = (s.extra || {}) as Record<string, unknown>
  modelMapping.value = typeof ex.model_mapping === 'string' ? ex.model_mapping : ''
  const fields = channelTypeOf(s.type).fields
  const pm = blankProviderModel(fields)
  for (const f of fields) {
    if (ex[f.key] !== undefined) pm[f.key] = ex[f.key]
  }
  Object.assign(providerModel, pm)
  rpmEnabled.value = (s.rpm_limit || 0) > 0
  rpmLimit.value = s.rpm_limit || 1000
  rpmRamp.value = s.rpm_ramp_minutes || 5
  proxyRaw.value = s.proxy || ''
  result.visible = false
  result.data = null
  await nextTick()
  restoring.value = false
}

// ---- 就地校验与提交 ----
const ready = computed(() =>
  pickedType.value > 0 && pickedGroup.value > 0 && pickedModels.value.length > 0 &&
  providerFieldsReady(channelFields.value, providerModel))

const label = ref('')

const keyCount = computed(() => {
  if (!keyRaw.value.trim()) return 0
  if (activeTab.value === 'single') return 1
  return scanKeys(keyRaw.value).count
})

function submit() {
  const s = props.supply
  if (!s) return
  if (proxyRaw.value.split(/\r?\n/).map(x => x.trim()).filter(Boolean).length > 1) {
    void ElMessageBox.alert(t('nasub.upload.proxySingleLine'), t('common.notice'),
      { confirmButtonText: t('common.dialogConfirm'), type: 'warning' })
    return
  }
  if (vertexJsonMode.value) {
    const bad = vertexJsonBadAt(keyRaw.value)
    if (bad > 0) {
      ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: bad }))
      return
    }
  }
  if (activeTab.value === 'batch' && keyCount.value > 50) {
    ElMessage.error(t('nasub.upload.tooMany'))
    return
  }
  void runSubmit(s)
}

async function runSubmit(s: SupplyRow) {
  submitting.value = true
  try {
    // 类型附加配置 + 模型映射（模板基线由服务端按命中模板补缺）
    const extra = { ...(buildExtra(channelFields.value, providerModel) ?? {}) }
    const mm = modelMapping.value.trim()
    if (mm) extra.model_mapping = mm
    const payload: Record<string, unknown> = {
      type: pickedType.value,
      group_id: pickedGroup.value,
      label: label.value,
      key: keyRaw.value,
      mode: mode.value,
      models: pickedModels.value.join(','),
      proxy: proxyRaw.value,
      rpm_limit: rpmEnabled.value ? rpmLimit.value : 0,
      rpm_ramp_minutes: rpmEnabled.value ? rpmRamp.value : 0,
      extra
    }
    if (mode.value === 'multi_to_single' && multiKeyMode.value) {
      payload.multi_key_mode = multiKeyMode.value
    }
    const res = await updateSupply(s.id, payload)
    result.data = (res.data ?? null) as SupplyUpdateResult | null
    result.visible = true
  } finally {
    submitting.value = false
  }
}

// ---- 结果卡 ----
const result = reactive<{ visible: boolean; data: SupplyUpdateResult | null }>({ visible: false, data: null })
const failed = computed<ChannelMatchOutcome[]>(() =>
  (result.data?.matches ?? []).filter(m => !m.ok))

function closeWithRefresh() {
  result.visible = false
  result.data = null
  visible.value = false
  emit('changed')
}
</script>

<style lang="scss" scoped>
.edit-hint {
  margin-bottom: 14px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.upload-grid {
  display: grid;
  grid-template-columns: minmax(0, 11fr) minmax(0, 13fr);
  gap: 24px;
  align-items: start;

  @media (max-width: 900px) {
    grid-template-columns: 1fr;
  }
}

.pane { min-width: 0; }

.type-required { color: var(--el-color-danger); }

.scheme-block {
  margin-top: 24px;
  margin-bottom: 14px;
}

.scheme-label {
  margin-bottom: 10px;
  font-weight: 600;
  font-size: 13px;
  color: var(--el-text-color-primary);
}

.scheme-required {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-weight: 400;
  font-size: 12px;
}

.scheme-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 6px;
}

.scheme-chip {
  padding: 7px 18px;
  border: 1px solid var(--el-border-color);
  border-radius: 999px;
  background: var(--el-bg-color);
  color: var(--el-text-color-regular);
  font-size: 13px;
  line-height: 1.4;
  cursor: pointer;
  transition: border-color 0.2s, background 0.2s, color 0.2s, box-shadow 0.2s;

  &:hover {
    border-color: var(--el-color-primary-light-5);
    color: var(--el-color-primary);
  }

  &.is-active {
    background: var(--el-color-primary);
    border-color: var(--el-color-primary);
    color: #fff;
    font-weight: 600;
    box-shadow: 0 2px 8px var(--el-color-primary-light-7);
  }
}

.scheme-row.is-error .scheme-chip:not(.is-active) {
  border-color: var(--el-color-danger-light-5);
}

.scheme-error-hint { color: var(--el-color-danger); }

.models-item,
.label-item {
  margin-top: 12px;
  width: 100%;
}

.type-hint { margin-bottom: 12px; }

.provider-fields { margin-bottom: 12px; }

.advanced-collapse {
  width: 100%;

  :deep(.el-collapse-item__content) { padding-bottom: 8px; }

  :deep(.el-collapse-item__header) { font-size: 13px; }

  .adv-stack {
    display: flex;
    flex-direction: column;
    align-items: stretch;
  }

  :deep(.el-form-item) {
    display: block;
    width: 100%;
  }

  :deep(.el-form-item__label) {
    display: flex;
    justify-content: flex-start;
    width: 100%;
    height: auto;
    margin-bottom: 8px;
    line-height: 20px;
  }

  :deep(.el-form-item__content) {
    display: flex;
    flex-direction: column;
    align-items: stretch;

    .form-hint { margin-left: 0; margin-top: 4px; }
  }
}

.rpm-block {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--el-border-color-lighter);
}

.rpm-switch-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.rpm-switch-label {
  font-size: 13px;
  color: var(--el-text-color-primary);
}

.rpm-item :deep(.el-input-number) { width: 160px; }

.proxy-item { margin-top: 12px; }

.mode-row { margin: 8px 0 4px; }

.mode-label {
  display: block;
  margin-bottom: 8px;
  font-weight: 600;
  font-size: 13px;
}

.submit-row {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 18px;
  padding-top: 14px;
  border-top: 1px solid var(--el-border-color-lighter);
}

.form-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

// 结果卡
.result-box {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.result-icon {
  margin-top: 2px;
  color: var(--el-color-success);
  font-size: 22px;
}

.result-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.result-warn {
  margin-top: 10px;
  color: var(--el-color-danger);
  font-size: 13px;
}

.failed-line {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
}

.result-note {
  margin-top: 10px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
</style>
