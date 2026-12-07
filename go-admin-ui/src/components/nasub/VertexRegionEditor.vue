<template>
  <div class="vreg" :data-json-field="field">
    <!-- 头部：可视化/手动编辑文字页签 + 填入模板（tokenrio 部署地区同款） -->
    <div class="vreg-head">
      <div class="vreg-tabs">
        <button type="button" class="vreg-tab" :class="{ 'is-active': mode === 'visual' }" @click="toVisual">
          {{ t('nasub.upload.vxVisual') }}
        </button>
        <span class="vreg-sep">/</span>
        <button type="button" class="vreg-tab" :class="{ 'is-active': mode === 'manual' }" @click="toManual">
          {{ t('nasub.upload.vxManual') }}
        </button>
      </div>
      <el-button class="vreg-fill" @click="fillTemplate">{{ t('nasub.upload.vxFillDefault') }}</el-button>
    </div>

    <!-- 可视化：默认区域 + 模型专用区域（一行 = 模型 + 区域 + 删除） -->
    <template v-if="mode === 'visual'">
      <div class="vreg-default">
        <span class="vreg-label">{{ t('nasub.upload.vxDefaultRegion') }}</span>
        <el-input v-model="def" placeholder="global" />
      </div>
      <div class="vreg-label">{{ t('nasub.upload.vxModelRegions') }}</div>
      <div v-for="(r, i) in rows" :key="i" class="vreg-row">
        <el-input v-model="r.model" :placeholder="t('nasub.upload.vxModelPh')" />
        <el-input v-model="r.region" :placeholder="t('nasub.upload.vxRegionPh')" />
        <el-icon class="vreg-trash" @click="rows.splice(i, 1)"><Delete /></el-icon>
      </div>
      <div class="vreg-add">
        <el-button type="primary" @click="rows.push({ model: '', region: '' })">
          <el-icon><Plus /></el-icon>
          {{ t('nasub.upload.vxAddModel') }}
        </el-button>
      </div>
    </template>

    <!-- 手动编辑：JSON 原文（不合法留在原文，切回可视化被拦） -->
    <template v-else>
      <el-input v-model="manual" type="textarea" :rows="4" />
      <p v-if="manualBad" class="vreg-bad">{{ t('nasub.upload.vxJsonBad') }}</p>
    </template>

    <div class="vreg-footer">{{ t('nasub.upload.vxFooter') }}</div>
  </div>
</template>

<script setup lang="ts">
/**
 * Vertex 部署区域编辑器（对齐 tokenrio 部署地区设计）：可视化 = 默认区域
 * 输入框 + 模型专用区域行（模型 → 区域，垃圾桶删除，主色「+ 添加模型区
 * 域」按钮），手动编辑 = JSON 原文。存储口径是 JSON 对象字符串
 * （{"default":"global", 模型: 区域, ...}），全空 = 未设置（emit ''，模板
 * 基线生效）。可视化态的改动即改即存；手动态的原文原样上送（后端
 * NormalizeVertexRegion 会把裸区域包成对象）。data-json-field 是保存闸门
 * （guardJsonFields）定位编辑器用的锚点。
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Delete, Plus } from '@element-plus/icons-vue'

interface RegionRow { model: string; region: string }

const props = withDefaults(defineProps<{
  /** JSON 对象字符串；'' = 未设置 */
  modelValue: string
  /** 保存闸门的编辑器定位标记（providerJsonFieldId） */
  field?: string
  /** 模板下发的部署地区基线（「填入模板」用，无则默认 global） */
  templateBaseline?: string
}>(), { field: '', templateBaseline: '' })

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const { t } = useI18n()

const mode = ref<'visual' | 'manual'>(props.modelValue && !looksLikeObject(props.modelValue) ? 'manual' : 'visual')
const def = ref('')
const rows = ref<RegionRow[]>([])
const manual = ref(props.modelValue)
const manualBad = ref(props.modelValue !== '' && !looksLikeObject(props.modelValue))
/** 本组件最近一次 emit 的字符串：父级回流的同值不重灌内部状态（避免输入
 *  时行数组重建导致光标/焦点丢失）。 */
let lastEmitted = props.modelValue

function looksLikeObject(v: string): boolean {
  try {
    const parsed: unknown = JSON.parse(v)
    return typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)
  } catch {
    return false
  }
}

function parseInto(v: string): boolean {
  if (!looksLikeObject(v)) return false
  const obj = JSON.parse(v) as Record<string, unknown>
  def.value = typeof obj.default === 'string' ? obj.default : ''
  rows.value = Object.entries(obj)
    .filter(([k, val]) => k !== 'default' && typeof val === 'string')
    .map(([k, val]) => ({ model: k, region: val as string }))
  return true
}

// 外部回填（模板基线合并/换分类重置）：与最近 emit 不同才重灌
watch(() => props.modelValue, v => {
  if (v === lastEmitted) return
  lastEmitted = v
  if (mode.value === 'visual' && parseInto(v)) return
  manual.value = v
  if (!looksLikeObject(v)) mode.value = 'manual'
})

// 初始灌入：合法对象走可视化，否则手动
if (props.modelValue && parseInto(props.modelValue)) {
  mode.value = 'visual'
} else {
  manual.value = props.modelValue
}

/** 序列化可视化状态：default 在前、行次序保持；全空 = 未设置（''）。 */
function serialize(): string {
  const obj: Record<string, string> = {}
  if (def.value.trim()) obj.default = def.value.trim()
  for (const r of rows.value) {
    if (r.model.trim() && r.region.trim()) obj[r.model.trim()] = r.region.trim()
  }
  return Object.keys(obj).length > 0 ? JSON.stringify(obj) : ''
}

function emitVisual(): void {
  lastEmitted = serialize()
  emit('update:modelValue', lastEmitted)
}

function toVisual(): void {
  if (!parseInto(manual.value)) {
    manualBad.value = true
    return
  }
  manualBad.value = false
  mode.value = 'visual'
}

function toManual(): void {
  manual.value = lastEmitted
  mode.value = 'manual'
}

/** 填入模板：模板基线优先，无基线用内置默认区域（global）。 */
function fillTemplate(): void {
  const target = props.templateBaseline.trim() || '{"default":"global"}'
  lastEmitted = target
  emit('update:modelValue', target)
  parseInto(target)
  mode.value = 'visual'
}

watch([def, rows], emitVisual, { deep: true })
watch(manual, v => {
  lastEmitted = v
  manualBad.value = false
  emit('update:modelValue', v)
})
</script>

<style lang="scss" scoped>
// 对齐 tokenrio 部署地区：整块包在圆角卡片里，页签在卡片头上
.vreg {
  width: 100%;
  padding: 14px 16px;
  border: 1px solid var(--el-border-color);
  border-radius: 10px;
  background: var(--el-bg-color);
}

.vreg-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
}

// 可视化/手动编辑：文字页签（斜杠分隔），选中加粗深色
.vreg-tabs {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.vreg-tab {
  padding: 0;
  border: none;
  background: none;
  font-size: 14px;
  font-weight: 600;
  color: var(--el-text-color-secondary);
  cursor: pointer;

  &.is-active { color: var(--el-text-color-primary); }
}

.vreg-sep {
  color: var(--el-text-color-secondary);
}

// 填入模板：浅灰圆角小按钮
.vreg-fill {
  margin: 0;
}

.vreg-default {
  display: flex;
  align-items: center;
  gap: 12px;

  .el-input { max-width: 100%; }
}

.vreg-label {
  display: block;
  margin: 12px 0 6px;
  color: var(--el-text-color-primary);
  font-size: 13px;
  font-weight: 600;
}

.vreg-row {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 8px;

  .el-input { flex: 1; }
}

.vreg-trash {
  color: var(--el-color-danger);
  font-size: 15px;
  cursor: pointer;
}

.vreg-add {
  display: flex;
  justify-content: center;
  margin-top: 4px;
}

.vreg-footer {
  margin-top: 12px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  text-align: center;
}

.vreg-bad {
  margin: 4px 0 0;
  color: var(--el-color-danger);
  font-size: 12px;
  line-height: 1.4;
}
</style>
