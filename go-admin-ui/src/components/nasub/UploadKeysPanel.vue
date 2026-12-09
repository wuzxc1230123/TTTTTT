<template>
  <div class="upload-keys-panel">

    <el-form label-position="top" class="keys-form" @submit.prevent>
      <!-- 单个 / 批量 Tab 决定整个表单的上传口径（对齐 tokenrio：表单顶部，
           不藏在密钥框里）——单个整段一把（多行 JSON 凭据除外），批量逐行拆 -->
      <el-tabs v-model="activeTab" class="key-tabs">
        <el-tab-pane :label="$t('nasub.uploadKeys.tabSingle')" name="single" />
        <el-tab-pane :label="$t('nasub.uploadKeys.tabBatch')" name="batch" />
      </el-tabs>

      <!-- 左右两栏（对齐 tokenrio 上传页）：左=选分类 → 标签/分组 → 高级
           选项 → 提交；右=所选分类的上传模板（格式说明 + 密钥框）。窄屏叠成单列 -->
      <div class="upload-grid">
        <div class="pane pane-config">
          <el-form-item :label="$t('nasub.uploadKeys.category')" required>
            <div v-if="loadingTypes" class="muted">{{ $t('common.loading') }}</div>
            <div v-else-if="types.length === 0" class="muted">{{ $t('nasub.uploadKeys.categoryEmpty') }}</div>
            <div v-else class="type-cards">
              <button
                v-for="t in types"
                :key="t.value"
                type="button"
                class="type-card"
                :class="{ active: t.value === pickedType }"
                :title="t.name"
                @click="pickedType = t.value"
              >
                <span
                  class="type-avatar"
                  :style="accentOf(t.typeCode) ? { background: accentOf(t.typeCode) } : undefined"
                >{{ t.name.slice(0, 1).toUpperCase() }}</span>
                <span class="type-name">{{ t.name }}</span>
                <span v-if="subtitleOf(t.typeCode)" class="type-sub">{{ subtitleOf(t.typeCode) }}</span>
              </button>
            </div>
          </el-form-item>

          <template v-if="selectedType">
            <!-- 标签：留空自动生成（分组不在此展示——那是推送规则的上游
                 分组，运营概念，供应商不选；空 = 全部接收分组） -->
            <el-form-item :label="$t('nasub.uploadKeys.label')">
              <el-input
                v-model="label"
                clearable
                :maxlength="40"
                :placeholder="$t('nasub.uploadKeys.labelPh')"
                class="label-input"
              />
            </el-form-item>

            <el-collapse class="advanced-options">
              <el-collapse-item :title="$t('nasub.uploadKeys.advanced')" name="advanced">
                <el-form-item :label="$t('nasub.uploadKeys.models')">
                  <!-- 可用模型范围（tokenrio 口径）：默认全部模型（摘要行），
                       点此自定义出复选清单（全选 + 搜索 + 已选 N/M）；
                       候选只能是命中规则聚合出的可推模型 -->
                  <div v-if="!modelsCustom" class="models-summary">
                    <span class="models-count">{{ $t('nasub.uploadKeys.modelsAllCount', { n: modelTotal }) }}</span>
                    <el-button link type="primary" @click="startCustomModels">
                      {{ $t('nasub.uploadKeys.modelsCustomize') }}
                    </el-button>
                  </div>
                  <div v-else class="models-box">
                    <div class="models-toolbar">
                      <el-checkbox
                        :model-value="modelsAllChecked"
                        @update:model-value="toggleAllModels"
                      >{{ $t('nasub.uploadKeys.modelsSelectAll') }}</el-checkbox>
                      <el-input
                        v-model="modelsQuery"
                        clearable
                        :placeholder="$t('nasub.uploadKeys.modelsSearchPh')"
                        class="models-search"
                      >
                        <template #suffix><el-icon><Search /></el-icon></template>
                      </el-input>
                      <span class="models-picked">
                        {{ $t('nasub.uploadKeys.modelsPicked', { picked: selectedModels.length, total: modelTotal }) }}
                      </span>
                      <el-button link type="primary" @click="allModels">
                        {{ $t('nasub.uploadKeys.modelsBackDefault') }}
                      </el-button>
                    </div>
                    <el-checkbox-group v-model="selectedModels" class="models-list">
                      <el-checkbox v-for="m in filteredModels" :key="m" :value="m">{{ m }}</el-checkbox>
                    </el-checkbox-group>
                    <div v-if="selectedModels.length === 0" class="form-hint">
                      <span class="hint-danger">{{ $t('nasub.uploadKeys.modelsNone') }}</span>
                    </div>
                  </div>
                  <div class="form-hint">{{ $t('nasub.uploadKeys.modelsHint') }}</div>
                </el-form-item>
                <el-form-item :label="$t('nasub.uploadKeys.rpm')">
                  <!-- RPM 保护（tokenrio 口径）：开关关闭 = 不限（rpm 0 上送）；
                       开启后出数值框 + 快捷值档位 -->
                  <div class="rpm-switch-row">
                    <el-switch v-model="rpmEnabled" />
                    <span class="rpm-switch-label">{{ $t('nasub.uploadKeys.rpmEnable') }}</span>
                  </div>
                  <template v-if="rpmEnabled">
                    <el-input-number v-model="rpm" :min="1" :max="1000000" :precision="0" controls-position="right" />
                    <div class="quick-row">
                      <span class="muted">{{ $t('nasub.uploadKeys.quickValues') }}</span>
                      <el-button v-for="v in RPM_QUICK_VALUES" :key="v" size="small" @click="rpm = v">
                        {{ v.toLocaleString() }}
                      </el-button>
                    </div>
                  </template>
                  <div class="form-hint">{{ $t('nasub.uploadKeys.rpmHint') }}</div>
                </el-form-item>
                <el-form-item :label="$t('nasub.uploadKeys.condition')">
                  <el-input v-model="condition" :maxlength="32" clearable />
                </el-form-item>
                <el-form-item :label="$t('nasub.uploadKeys.remark')">
                  <el-input v-model="remark" type="textarea" :rows="3" :maxlength="255" show-word-limit />
                </el-form-item>
              </el-collapse-item>
            </el-collapse>
            <div class="submit-row">
              <el-button
                type="primary"
                :loading="submitting"
                :disabled="!canSubmit"
                @click="submit"
              >
                {{ activeTab === 'batch' ? $t('nasub.uploadKeys.submitBatch') : $t('nasub.uploadKeys.submitSingle') }}
              </el-button>
              <span v-if="submitting" class="muted">{{ $t('nasub.uploadKeys.submitting') }}</span>
            </div>
          </template>
        </div>

        <!-- 右：上传模板（选中分类后给出该类型的密钥格式口径） -->
        <div v-if="selectedType" class="pane pane-key">
          <div class="template-heading">{{ $t('nasub.uploadKeys.templateTitle', { name: selectedType.name }) }}</div>
          <div class="form-hint">{{ $t('nasub.uploadKeys.templateHint') }}</div>
          <el-alert v-if="typeHint" type="info" :closable="false" class="template-alert">
            <div class="alert-body">{{ typeHint }}</div>
          </el-alert>
          <el-form-item :label="$t('nasub.uploadKeys.key')">
            <el-input
              v-model="keyRaw"
              type="textarea"
              :rows="8"
              :placeholder="keyPlaceholder"
            />
            <!-- Vertex 服务账号 JSON：虚线上传区，文件内容整段读进密钥框 -->
            <div
              v-if="typeTemplate.jsonUpload && activeTab === 'single'"
              class="key-upload-zone"
              @click="fileInput?.click()"
            >
              <el-icon><UploadFilled /></el-icon>
              <span>{{ $t('nasub.uploadKeys.jsonUpload') }}</span>
            </div>
            <input ref="fileInput" type="file" accept=".json,application/json" hidden @change="onJsonFiles">
            <div class="form-hint key-hint">
              <template v-if="singleMultiBad">
                <span class="hint-danger">{{ $t('nasub.uploadKeys.singleMulti') }}</span>
              </template>
              <template v-else-if="segCheck.bad > 0">
                <span class="hint-danger">{{ $t('nasub.uploadKeys.segmentBad', { n: segCheck.firstBad, segs: typeTemplate.segments }) }}</span>
              </template>
              <template v-else-if="activeTab === 'batch' && scan.count > 0">
                {{ $t('nasub.uploadKeys.countNote', { count: scan.keys.length, total: scan.count }) }}
                <span v-if="scan.deduped > 0">· {{ $t('nasub.uploadKeys.dedupNote', { n: scan.deduped }) }}</span>
                <span v-if="scan.keys.length > UPLOAD_KEY_LINES_MAX" class="hint-danger">
                  · {{ $t('nasub.uploadKeys.linesMax') }}
                </span>
              </template>
              <template v-else>{{ $t('nasub.uploadKeys.keyHint') }}</template>
            </div>
          </el-form-item>
        </div>
      </div>
    </el-form>

    <!-- 回执：计划命中 + 被排除站点 + 异步说明（本页只管上传；提交的推进
         现状与生命周期操作在后台密钥管理页） -->
    <UploadKeysResultDialog v-model:visible="resultVisible" :result="result" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Search, UploadFilled } from '@element-plus/icons-vue'

import UploadKeysResultDialog from '@/components/nasub/UploadKeysResultDialog.vue'
import {
  listSupplyKeyOptions, uploadKeys,
  type SupplyKeyUploadOption, type SupplyKeyCreateResult
} from '@/api/nasub'
import {
  nextRequestId, scanKeys, UPLOAD_KEY_LINES_MAX, RPM_QUICK_VALUES, buildUploadPayload,
  typeTemplateOf, TYPE_ACCENTS, checkKeySegments, type UploadMode
} from '@/constants/uploadKeys'

/**
 * 上传密钥面板（供应商工作台「渠道 · 上传密钥」页，按 tokenrio.com/upload
 * 实页对齐的口径）：顶部「单个 / 批量」Tab 决定整表口径——单个整段一把
 * （多行 JSON 凭据除外），批量逐行 ≤50；下方左右两栏（窄屏叠单列）——
 * 左栏选渠道分类（候选 = 工作台 /upload-options 端点给的「启用站点 ×
 * 启用规则 × 有可推模型 × 有类型码」的分类，卡片带品牌色头像与副标题）→
 * 标签（留空自动生成；推送规则的「上游分组」不在此展示——那是运营概念，
 * 供应商不选，全部接收分组）→ 高级选项（可用模型范围默认全部模型、点此
 * 自定义出全选/搜索/已选 N/M 的复选清单；RPM 保护开关 + 快捷值；号况；
 * 备注）；右栏是所选分类的上传模板——按类型码给格式说明、专属占位与
 * 逐行段校验（Azure 三段 / AWS 两段；Vertex 服务账号 JSON 走上传区）。
 * 命中面由服务端展开成渠道任务异步推送，幂等键成功换新/失败保留。本页
 * 只管上传：提交的推进现状与生命周期操作在后台密钥管理页。
 */
defineOptions({ name: 'NaSubUploadKeysPanel' })

const { t } = useI18n()

const loadingTypes = ref(false)
const types = ref<SupplyKeyUploadOption[]>([])
const pickedType = ref('')
const label = ref('')
const selectedModels = ref<string[]>([])
const modelsCustom = ref(false)
const rpm = ref(0)
const condition = ref('')
const remark = ref('')
const selectedType = computed(() => types.value.find(item => item.value === pickedType.value))
watch(pickedType, () => {
  selectedModels.value = []
  modelsCustom.value = false
  keyRaw.value = ''
  requestId.value = nextRequestId()
})
const activeTab = ref<'single' | 'batch'>('single')
const keyRaw = ref('')
const submitting = ref(false)
const requestId = ref(nextRequestId())

onMounted(async() => {
  loadingTypes.value = true
  try {
    // 上号选项（工作台自己的门 /upload-options）：服务端只回接得了单的
    // 分类（启用站点 × 启用规则 × 有可推模型 × 有类型码），默认选第一枚
    const res = await listSupplyKeyOptions()
    types.value = res.data ?? []
    if (types.value.length > 0) {
      pickedType.value = types.value[0].value
    }
  } finally {
    loadingTypes.value = false
  }
})

const mode = computed<UploadMode>(() => (activeTab.value === 'batch' ? 'batch' : 'single'))
const scan = computed(() => scanKeys(keyRaw.value))
// 单个上传的多行守卫：多行且不是 JSON 凭据 = 把几把密钥当了一把（与后端
// single_multi 同口径），前置拦下不发请求。JSON 凭据（含缩进美化过的整段
// 服务账号）整体是一把，不拦也不逐行校验。
const singleMultiBad = computed(() => {
  const raw = keyRaw.value.trim()
  return mode.value === 'single' && scan.value.count > 1 &&
    !raw.startsWith('{') && !raw.startsWith('[')
})

// ---- 上传模板：随选中分类的类型码取格式口径（说明/占位/段数/JSON 上传），
// 未知类型码走通用模板（通用占位，无格式校验）----
const typeTemplate = computed(() => typeTemplateOf(selectedType.value?.typeCode ?? 0))
const typeHint = computed(() => {
  const hintKey = typeTemplate.value.hintKey
  return hintKey ? t(`nasub.uploadKeys.typeHints.${hintKey}`) : ''
})
const keyPlaceholder = computed(() => {
  const own = mode.value === 'single'
    ? typeTemplate.value.placeholderSingle
    : typeTemplate.value.placeholderBatch
  return own || t(mode.value === 'single' ? 'nasub.uploadKeys.singlePh' : 'nasub.uploadKeys.batchPh')
})
/** 分类卡片头像品牌色（未知类型码 undefined → 组件回退主色底） */
const accentOf = (typeCode: number) => TYPE_ACCENTS[typeCode]
/** 分类卡片副标题（tokenrio 口径：品牌描述行；未知类型码无副标题） */
const subtitleOf = (typeCode: number) => {
  const hintKey = typeTemplateOf(typeCode).hintKey
  return hintKey ? t(`nasub.uploadKeys.typeSubtitles.${hintKey}`) : ''
}

// 段校验：批量逐行；单个整段一把（JSON 凭据不按行拆，跳过）
const segLines = computed(() => {
  if (typeTemplate.value.segments === 0) return []
  if (mode.value === 'batch') return scan.value.keys
  const raw = keyRaw.value.trim()
  if (raw === '' || raw.startsWith('{') || raw.startsWith('[')) return []
  return [raw]
})
const segCheck = computed(() => checkKeySegments(typeTemplate.value.segments, segLines.value))

// ---- 可用模型范围（tokenrio 口径）：默认全部（摘要行，空数组上送 = 后端
// 按可推模型全集推）；点此自定义出复选清单（进入即全选），清空到底拦提交 ----
const modelsQuery = ref('')
const modelTotal = computed(() => (selectedType.value?.models ?? []).length)
const filteredModels = computed(() => {
  const list = selectedType.value?.models ?? []
  const q = modelsQuery.value.trim().toLowerCase()
  return q ? list.filter(m => m.toLowerCase().includes(q)) : list
})
const modelsAllChecked = computed(() =>
  modelTotal.value > 0 && selectedModels.value.length === modelTotal.value
)
function startCustomModels() {
  modelsCustom.value = true
  selectedModels.value = [...(selectedType.value?.models ?? [])]
  modelsQuery.value = ''
}
function toggleAllModels(checked: boolean | string | number) {
  if (checked) selectedModels.value = [...(selectedType.value?.models ?? [])]
  else selectedModels.value = []
}
function allModels() {
  modelsCustom.value = false
  selectedModels.value = []
  modelsQuery.value = ''
}

// ---- RPM 保护（tokenrio 口径）：开关关闭 = 不限（rpm 0 上送）；开启给
// 快捷值档位里的默认档 ----
const rpmEnabled = ref(false)
watch(rpmEnabled, on => {
  if (on && rpm.value === 0) rpm.value = RPM_QUICK_VALUES[0]
  if (!on) rpm.value = 0
})

// Vertex 服务账号 JSON：上传区选文件，内容整段读进密钥框（只认单个模式）
const fileInput = ref<HTMLInputElement | null>(null)
function onJsonFiles(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) {
    const reader = new FileReader()
    reader.onload = () => { keyRaw.value = String(reader.result ?? '') }
    reader.readAsText(file)
  }
  input.value = ''
}

const canSubmit = computed(() =>
  !submitting.value && !!selectedType.value && keyRaw.value.trim() !== '' && !singleMultiBad.value &&
  segCheck.value.bad === 0 &&
  (!modelsCustom.value || selectedModels.value.length > 0) &&
  (mode.value === 'single' || scan.value.keys.length <= UPLOAD_KEY_LINES_MAX)
)

const resultVisible = ref(false)
const result = ref<SupplyKeyCreateResult>({ label: '', replayed: false, keyCount: 0, tasks: 0, matches: [], skipped: [] })

async function submit() {
  if (submitting.value) return
  if (!canSubmit.value) {
    ElMessage.warning(t('nasub.uploadKeys.categoryNeed'))
    return
  }
  submitting.value = true
  try {
    const payload = buildUploadPayload({
      channelType: pickedType.value,
      label: label.value,
      mode: mode.value,
      key: keyRaw.value,
      models: selectedModels.value, rpm: rpm.value,
      condition: condition.value, remark: remark.value,
      requestId: requestId.value
    })
    const res = await uploadKeys(payload)
    result.value = res.data
    resultVisible.value = true
    // 成功（含回放）即弃键：同一文本再贴是新提交；失败保留，重试由服务端去重
    requestId.value = nextRequestId()
    keyRaw.value = ''
  } catch {
    // 失败：错误已由请求拦截器上报；幂等键与密钥原样保留——修复网络后
    // 直接重提，服务端按同一键去重，不会重复建行。
  } finally {
    submitting.value = false
  }
}
</script>

<style lang="scss" scoped>

.muted { color: var(--el-text-color-secondary); }

.keys-form { max-width: 1080px; }

// 左右两栏（对齐 tokenrio 上传页）：左=配置，右=上传模板；窄屏叠单列
.upload-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 32px;
  align-items: start;
}

@media (max-width: 960px) {
  .upload-grid { grid-template-columns: 1fr; gap: 20px; }
}

.label-input { max-width: 360px; }

.type-cards {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  width: 100%;
}

.type-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  min-width: 108px;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color);
  border-radius: var(--ga-radius);
  background: var(--el-bg-color);
  cursor: pointer;
  transition: border-color 0.15s, box-shadow 0.15s;

  &:hover:not(.disabled) { border-color: var(--el-color-primary-light-5); }

  &.active {
    border-color: var(--el-color-primary);
    box-shadow: 0 0 0 1px var(--el-color-primary) inset;
  }

  .type-avatar {
    width: 32px;
    height: 32px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: #fff;
    font-weight: 700;
    background: var(--el-color-primary);
  }

  .type-name { font-size: 13px; color: var(--el-text-color-primary); }

  .type-sub {
    font-size: 11px;
    line-height: 1.3;
    color: var(--el-text-color-secondary);
    text-align: center;
  }
}

.key-tabs { width: 100%; margin-bottom: 8px; }
.template-heading { margin: 0 0 6px; font-weight: 600; }
.template-alert { margin: 10px 0 4px; width: 100%; }
.advanced-options { margin-bottom: 20px; }

// 可用模型范围（tokenrio 口径）：摘要行 / 复选清单盒
.models-summary {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;

  .models-count { color: var(--el-text-color-regular); }
}

.models-box {
  width: 100%;
  border: 1px solid var(--el-border-color);
  border-radius: var(--ga-radius);
  padding: 10px 12px;
}

.models-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 8px;

  .models-search { width: 180px; }

  .models-picked {
    margin-left: auto;
    font-size: 12px;
    color: var(--el-text-color-secondary);
  }
}

.models-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: 220px;
  overflow-y: auto;
}

// RPM 保护开关行 + 快捷值档位（tokenrio 口径）
.rpm-switch-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;

  .rpm-switch-label { color: var(--el-text-color-regular); }
}

.quick-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}

// Vertex JSON 凭据上传区（与旧上号页同款虚线框）
.key-upload-zone {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  padding: 10px 0;
  margin-top: 8px;
  border: 1px dashed var(--el-border-color);
  border-radius: var(--ga-radius);
  color: var(--el-text-color-secondary);
  font-size: 13px;
  cursor: pointer;
  transition: border-color 0.2s, color 0.2s;

  &:hover {
    border-color: var(--el-color-primary);
    color: var(--el-color-primary);
  }
}

.form-hint {
  font-size: 12px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
  width: 100%;

  .hint-danger { color: var(--el-color-danger); }
}

.submit-row {
  display: flex;
  align-items: center;
  gap: 12px;
}

.hint-danger { color: var(--el-color-danger); }
</style>
