<template>
  <el-dialog
    v-model="visibleModel"
    :title="title"
    width="800px"
    top="10vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <div class="test-bar">
      <el-button type="primary" :disabled="!models.length || running" @click="runAll">
        {{ $t('nasub.modelTest.testAll', { n: models.length }) }}
      </el-button>
    </div>
    <el-table :data="pagedModels" row-key="model" @sort-change="onSortChange">
      <el-table-column :label="$t('nasub.modelTest.colModel')" prop="model" sortable="custom" min-width="180" show-overflow-tooltip />
      <el-table-column :label="$t('nasub.modelTest.colStatus')" width="110">
        <template #default="{ row }">
          <span :class="['status-text', stateClass(row.model)]">{{ stateText(row.model) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.modelTest.colResult')" min-width="220" show-overflow-tooltip>
        <template #default="{ row }">
          <span :class="{ 'result-fail': isFail(row.model) }">{{ resultText(row.model) }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.modelTest.colAction')" width="80" align="right">
        <template #default="{ row }">
          <el-button
            link
            type="primary"
            :icon="CaretRight"
            :disabled="running || stateOf(row.model) === 'testing'"
            :title="$t('nasub.modelTest.rowTest')"
            :aria-label="$t('nasub.modelTest.rowTest')"
            @click="runOne(row.model)"
          />
        </template>
      </el-table-column>
      <template #empty>
        <div class="muted">{{ $t('nasub.modelTest.none') }}</div>
      </template>
    </el-table>
    <el-pagination
      v-model:current-page="page"
      v-model:page-size="pageSize"
      :total="models.length"
      :page-sizes="[30, 50, 100]"
      layout="total, sizes, prev, pager, next"
      class="test-pager"
    />
    <template #footer>
      <el-button :disabled="running" @click="visibleModel = false">{{ $t('nasub.modelTest.close') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CaretRight } from '@element-plus/icons-vue'

/**
 * 模型测试弹窗（new-api 渠道测试的模型清单形态，可复用）：一行一个模型，
 * 「测试全部 {n} 个模型」逐个顺序跑（每个都是一次真实模型调用，并发会打
 * 爆站点也拉不出真实时延），行内按钮测单个；状态 未测试/测试中/成功/失败，
 * 结果回时延或失败原因。组件只管清单与编排：模型清单与执行方式由调用方
 * 给——models + run(model)，run 返回逐目标结果（多渠道提交逐站点测，单
 * 渠道只有一个目标），本组件不关心渠道从哪来。
 */
defineOptions({ name: 'NaSubChannelModelTestDialog' })

/** 一个目标的测试结果。label 是目标名（站点名等）；单目标留空 = 结果列
 * 只显示结果本体，不冠名。 */
export interface ModelTestOutcome {
  label?: string
  ok: boolean
  msg: string
  seconds: number
}

const props = defineProps<{
  visible: boolean
  title?: string
  /** 待测模型名清单（调用方去重后给） */
  models: string[]
  /** 测一个模型：调用方决定打哪些渠道（顺序执行），逐目标回结果 */
  run: (model: string) => Promise<ModelTestOutcome[]>
}>()

const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()

const { t } = useI18n()

const visibleModel = computed({
  get: () => props.visible,
  set: (v: boolean) => emit('update:visible', v)
})

type RowState = 'idle' | 'testing' | 'ok' | 'fail'
const results = ref<Record<string, { state: RowState; outcomes: ModelTestOutcome[] }>>({})

const stateOf = (model: string): RowState => results.value[model]?.state ?? 'idle'
const stateClass = (model: string) => stateOf(model)
const isFail = (model: string) => stateOf(model) === 'fail'
const stateText = (model: string) => t(`nasub.modelTest.${stateOf(model)}`)

// 结果列：单目标只显结果本体（时延或原因），多目标逐目标冠名分号连
function resultText(model: string): string {
  const outcomes = results.value[model]?.outcomes ?? []
  if (!outcomes.length) return '-'
  const seg = (o: ModelTestOutcome) =>
    o.ok ? `${o.seconds.toFixed(1)}s` : (o.msg || t('nasub.modelTest.requestFailed'))
  if (outcomes.length === 1) return seg(outcomes[0])
  return outcomes
    .map(o => `${o.label || '#'} ${o.ok ? seg(o) : `${t('nasub.modelTest.fail')}：${seg(o)}`}`)
    .join('；')
}

// ---- 排序 + 分页：全清单排序（分页切片前），默认插入序 ----
const sort = ref<{ order: 'ascending' | 'descending' | null }>({ order: null })
const sortedModels = computed(() => {
  const list = Array.from(new Set(props.models))
  if (sort.value.order) {
    const cmp = sort.value.order === 'ascending' ? 1 : -1
    return [...list].sort((a, b) => a.localeCompare(b) * cmp)
  }
  return list
})
function onSortChange({ prop, order }: { prop: string; order: 'ascending' | 'descending' | null }) {
  if (prop === 'model') sort.value.order = order
}

const page = ref(1)
const pageSize = ref(30)
// el-table 要对象行（row-key 取 model 字段），字符串名单在这里包成行
const pagedModels = computed(() =>
  sortedModels.value
    .slice((page.value - 1) * pageSize.value, page.value * pageSize.value)
    .map(model => ({ model }))
)

// ---- 执行：逐模型顺序跑；关弹窗即停后续调度（在途那次照常落结果） ----
const running = ref(false)

async function runOne(model: string) {
  if (stateOf(model) === 'testing') return
  results.value[model] = { state: 'testing', outcomes: [] }
  try {
    const outcomes = await props.run(model)
    const ok = outcomes.length > 0 && outcomes.every(o => o.ok)
    results.value[model] = { state: ok ? 'ok' : 'fail', outcomes }
  } catch {
    // 请求层已弹错（request 拦截器口径）；行上再落一条失败结果
    results.value[model] = { state: 'fail', outcomes: [{ ok: false, msg: t('nasub.modelTest.requestFailed'), seconds: 0 }] }
  }
}

async function runAll() {
  if (running.value) return
  running.value = true
  try {
    for (const model of sortedModels.value) {
      // 关弹窗：剩下的不再发起
      if (!props.visible) return
      await runOne(model)
    }
  } finally {
    running.value = false
  }
}

// 打开（或换一批模型）即清状态：进来永远是一张未测试的干净清单
watch(() => props.visible, visible => {
  if (!visible) return
  results.value = {}
  sort.value.order = null
  page.value = 1
  pageSize.value = 30
})
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.test-bar { margin-bottom: 12px; }

.test-pager { margin-top: 12px; justify-content: flex-end; }

.status-text {
  &.idle { color: var(--el-text-color-secondary); }
  &.testing { color: var(--el-color-primary); }
  &.ok { color: var(--el-color-success); }
  &.fail { color: var(--el-color-danger); }
}

.result-fail { color: var(--el-color-danger); }
</style>
