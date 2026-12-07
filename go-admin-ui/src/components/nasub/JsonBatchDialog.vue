<template>
  <el-dialog
    :model-value="visible"
    :title="$t('nasub.editors.batchTitle')"
    width="640px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg json-batch-dialog"
    @update:model-value="emit('update:visible', $event)"
    @open="reset"
  >
    <p class="batch__sub">{{ $t('nasub.editors.batchIntro', { name }) }}</p>

    <!-- 1. 做什么：这批名字是上游名（推出用户叫什么）还是用户叫的名字（推出上游名） -->
    <el-radio-group v-model="direction" class="batch__direction">
      <el-radio-button value="alias">{{ $t('nasub.editors.batchAlias') }}</el-radio-button>
      <el-radio-button value="upstream">{{ $t('nasub.editors.batchUpstream') }}</el-radio-button>
    </el-radio-group>
    <p class="batch__note">{{ $t(direction === 'alias' ? 'nasub.editors.batchAliasHint' : 'nasub.editors.batchUpstreamHint') }}</p>

    <div class="batch__grid">
      <!-- 2. 选模型 -->
      <section class="batch__pane">
        <h4 class="batch__step">{{ $t('nasub.editors.batchStepPick') }}</h4>
        <div class="batch__pick-tools">
          <el-input v-model="search" clearable :placeholder="$t('nasub.editors.batchSearchPh')">
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-checkbox
            class="batch__all"
            :model-value="allVisiblePicked"
            :indeterminate="someVisiblePicked"
            :disabled="!visibleCandidates.length"
            @change="toggleAll"
          >
            {{ $t('nasub.editors.batchPickAll') }}
          </el-checkbox>
        </div>
        <div class="batch__list">
          <el-checkbox-group v-model="selected">
            <el-checkbox v-for="name in visibleCandidates" :key="name" :value="name" class="batch__item">
              <span class="batch__name">{{ name }}</span>
            </el-checkbox>
          </el-checkbox-group>
          <p v-if="!visibleCandidates.length" class="batch__none">{{ $t('nasub.editors.batchNoMatch') }}</p>
        </div>
        <p class="batch__note">{{ $t('nasub.editors.batchPicked', { picked: selected.length, total: candidates.length }) }}</p>
      </section>

      <!-- 3. 定规则 → 4. 预览 -->
      <section class="batch__pane">
        <h4 class="batch__step">{{ $t('nasub.editors.batchStepRule') }}</h4>
        <div class="batch__rule">
          <el-select v-model="ruleType" class="batch__rule-type">
            <el-option v-for="opt in RULE_TYPES" :key="opt" :value="opt" :label="$t(`nasub.editors.rule_${opt}`)" />
          </el-select>
          <template v-if="ruleType === 'replace'">
            <el-input v-model="find" :placeholder="$t('nasub.editors.ruleFindPh')" :aria-label="$t('nasub.editors.ruleFind')" />
            <span class="batch__rule-sep">→</span>
            <el-input v-model="replaceWith" :placeholder="$t('nasub.editors.ruleWithPh')" :aria-label="$t('nasub.editors.ruleWith')" />
          </template>
          <el-input
            v-else
            v-model="affix"
            :placeholder="$t(ruleType === 'add-prefix' ? 'nasub.editors.rulePrefixPh' : 'nasub.editors.ruleSuffixPh')"
            :aria-label="$t('nasub.editors.ruleAffix')"
          />
        </div>
        <p v-if="ruleType === 'strip-prefix' || ruleType === 'strip-suffix'" class="batch__note">
          {{ $t('nasub.editors.ruleStripHint') }}
        </p>

        <h4 class="batch__step batch__step--preview">{{ $t('nasub.editors.batchStepPreview') }}</h4>
        <div class="batch__preview">
          <div class="batch__preview-head">
            <span>{{ $t('nasub.editors.batchFrom') }}</span>
            <span />
            <span>{{ $t('nasub.editors.batchTo') }}</span>
          </div>
          <div v-if="derivation.pairs.length" class="batch__pairs">
            <div v-for="pair in derivation.pairs" :key="pair.from" class="batch__pair">
              <span class="batch__pair-name">{{ pair.from }}</span>
              <el-icon class="batch__pair-arrow"><Right /></el-icon>
              <span class="batch__pair-name">{{ pair.to }}</span>
            </div>
          </div>
          <p v-else class="batch__none">{{ $t('nasub.editors.batchPreviewEmpty') }}</p>
          <p v-if="derivation.unchanged.length" class="batch__note">
            {{ $t('nasub.editors.batchUnchanged', { count: derivation.unchanged.length }) }}
          </p>
          <p v-if="derivation.conflicts.length" class="batch__note is-warn">
            {{ $t('nasub.editors.batchConflicts', { count: derivation.conflicts.length }) }}
          </p>
        </div>
      </section>
    </div>

    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :disabled="!derivation.pairs.length" @click="apply">
        {{ $t('nasub.editors.batchApply', { count: derivation.pairs.length }) }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Right, Search } from '@element-plus/icons-vue'

import { deriveMappingPairs, mergeMappingPairs, type MappingRule } from '@/constants/jsonField'
import { i18n } from '@/lang'

/**
 * 批量添加映射：勾一批模型名，按同一条改名规则（加/去前后缀、替换文本）
 * 一次生成一整批映射，并进现有映射（已有的请求名留在原位、换成新的上游
 * 名，新的追加在后）。只做「映射」这一种字段。
 *
 * 每次打开都从零开始、默认一个都不勾：批量动作不该替用户做主选哪些模型。
 */
const props = withDefaults(defineProps<{
  visible?: boolean
  /** 可选的名字（模板/分组的模型清单）。 */
  candidates?: string[]
  /** 现有映射文本（并进去的那一份）。 */
  current?: string
  /** 字段名，说明文案里用。 */
  name?: string
}>(), { visible: false, candidates: () => [], current: '', name: '' })

const emit = defineEmits<{
  'update:visible': [value: boolean]
  /** 并好的新映射文本。 */
  apply: [value: string]
}>()

const { t } = i18n.global

const RULE_TYPES = ['add-suffix', 'add-prefix', 'strip-suffix', 'strip-prefix', 'replace'] as const
type RuleType = typeof RULE_TYPES[number]

const search = ref('')
const selected = ref<string[]>([])
const direction = ref<'alias' | 'upstream'>('alias')
const ruleType = ref<RuleType>('add-suffix')
const affix = ref('')
const find = ref('')
const replaceWith = ref('')

/** 打开即重置：上一批的选择与规则不带过来。 */
function reset() {
  search.value = ''
  selected.value = []
  direction.value = 'alias'
  ruleType.value = 'add-suffix'
  affix.value = ''
  find.value = ''
  replaceWith.value = ''
}

const visibleCandidates = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return keyword ? props.candidates.filter(name => name.toLowerCase().includes(keyword)) : props.candidates
})
const allVisiblePicked = computed(() =>
  visibleCandidates.value.length > 0 && visibleCandidates.value.every(name => selected.value.includes(name)))
const someVisiblePicked = computed(() =>
  !allVisiblePicked.value && visibleCandidates.value.some(name => selected.value.includes(name)))

/** 全选/取消全选只作用于「看得见的」那些——搜索框里滤掉的保持原状。 */
function toggleAll(on: unknown) {
  const visible = new Set(visibleCandidates.value)
  const kept = selected.value.filter(name => !visible.has(name))
  selected.value = on === true ? [...kept, ...visibleCandidates.value] : kept
}

const rule = computed<MappingRule>(() => {
  if (ruleType.value === 'add-prefix') return { type: 'add-prefix', affix: affix.value }
  if (ruleType.value === 'add-suffix') return { type: 'add-suffix', affix: affix.value }
  if (ruleType.value === 'strip-prefix') return { type: 'strip-prefix', affixes: affix.value }
  if (ruleType.value === 'strip-suffix') return { type: 'strip-suffix', affixes: affix.value }
  return { type: 'replace', find: find.value, with: replaceWith.value }
})

/** 预览按候选顺序生成，与勾选的先后无关。 */
const derivation = computed(() => {
  const order = new Map(props.candidates.map((name, i) => [name, i]))
  const picked = [...selected.value].sort((a, b) => (order.get(a) ?? 0) - (order.get(b) ?? 0))
  return deriveMappingPairs(picked, direction.value === 'alias', rule.value)
})

function apply() {
  const merged = mergeMappingPairs(props.current, derivation.value.pairs)
  if (merged === null) {
    // 现有映射本身不是合法的「名 → 名」对象：并进去只会把问题带过去
    ElMessage.warning(t('nasub.editors.batchCurrentInvalid', { name: props.name }))
    return
  }
  emit('apply', merged)
  emit('update:visible', false)
}
</script>

<style lang="scss" scoped>
.batch__sub {
  margin: -4px 0 16px;
  color: var(--ga-text-2);
  font-size: 13px;
  line-height: 1.6;
}

.batch__direction { margin-bottom: 8px; }

.batch__note {
  margin: 8px 0 0;
  color: var(--ga-text-3);
  font-size: 12px;
  line-height: 1.6;

  &.is-warn { color: var(--el-color-warning-dark-2, var(--el-color-warning)); }
}

.batch__grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 16px;
  margin-top: 18px;

  @media (max-width: 720px) {
    grid-template-columns: 1fr;
  }
}

.batch__pane {
  min-width: 0;
  padding: 14px 16px;
  border: 1px solid var(--ga-border-light);
  border-radius: var(--ga-radius-lg);
}

.batch__step {
  margin: 0 0 10px;
  color: var(--ga-text-1);
  font-size: 13px;
  font-weight: 600;

  &--preview { margin-top: 16px; }
}

.batch__pick-tools {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 10px;

  .el-input { flex: 1; min-width: 0; }
}

.batch__all {
  flex: none;
  margin: 0;
}

.batch__list {
  max-height: 260px;
  padding: 4px 8px 4px 4px;
  overflow: auto;
  border: 1px solid var(--ga-border-light);
  border-radius: var(--ga-radius);
}

.batch__item {
  display: flex;
  margin: 0;
  padding: 5px 8px;
  border-radius: var(--ga-radius-sm);

  &:hover { background: var(--ga-bg-hover); }
}

.batch__name {
  font-size: 13px;
  word-break: break-all;
}

.batch__none {
  padding: 18px 0;
  margin: 0;
  color: var(--ga-text-3);
  font-size: 13px;
  text-align: center;
}

.batch__rule {
  display: flex;
  align-items: center;
  gap: 8px;
}

.batch__rule-type { flex: none; width: 128px; }

.batch__rule :deep(.el-input:not(.batch__rule-type)) { flex: 1; min-width: 0; }

.batch__rule-sep {
  flex: none;
  color: var(--ga-text-3);
}

.batch__preview {
  padding: 10px 12px;
  border: 1px solid var(--ga-border-light);
  border-radius: var(--ga-radius);
}

.batch__preview-head {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 16px minmax(0, 1fr);
  gap: 8px;
  margin-bottom: 6px;
  color: var(--ga-text-3);
  font-size: 12px;
}

.batch__pairs {
  display: flex;
  max-height: 190px;
  flex-direction: column;
  gap: 4px;
  overflow: auto;
}

.batch__pair {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 16px minmax(0, 1fr);
  gap: 8px;
  align-items: start;
  font-family: var(--ga-font-mono);
  font-size: 12px;
  line-height: 1.6;
}

.batch__pair-name {
  word-break: break-all;
}

.batch__pair-arrow {
  margin-top: 3px;
  color: var(--ga-text-3);
}
</style>
