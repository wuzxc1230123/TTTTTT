<template>
  <el-dialog
    v-model="visible"
    :title="$t('nasub.discountGroup.details.title', { name: group?.name ?? '' })"
    width="980px"
    top="8vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <!-- 恒展开的摊平表：类型行后直接跟模型行，无展开/收起 -->
    <el-table v-loading="loading" :data="flatRows" row-key="key" border size="small" class="details-table" :row-class-name="rowClass">
      <el-table-column :label="$t('nasub.discountGroup.details.colType')" min-width="150">
        <template #default="{ row }">
          <span v-if="row.kind === 'type'" class="type-name">{{ typeLabel(row.channelType) }}</span>
          <span v-else-if="row.kind === 'line'" class="line-model" :title="row.model">{{ row.model }}</span>
          <span v-else class="muted type-empty">{{ $t('nasub.discountGroup.details.typeEmpty') }}</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.discountGroup.details.colSet')" min-width="130">
        <template #default="{ row }">
          <span v-if="row.kind === 'type'" class="set-count">{{ row.setCount }} / {{ row.total }}</span>
          <div v-else-if="row.kind === 'line'" class="rate-line">
            <!-- 空值 = 无折扣：输入框留空占位「无折扣」，填数即设折扣 -->
            <el-input-number
              v-model="row.line.rate"
              :min="0"
              :max="99"
              :step="0.1"
              :precision="2"
              controls-position="right"
              :placeholder="$t('nasub.discountGroup.details.ratePh')"
            />
            <el-button link type="danger" @click="clearRate(row.line)">
              {{ $t('nasub.discountGroup.details.clear') }}
            </el-button>
          </div>
        </template>
      </el-table-column>
    </el-table>

    <div class="hints">{{ $t('nasub.discountGroup.details.rateHint') }}；{{ $t('nasub.discountGroup.details.replaceHint') }}</div>

    <template #footer>
      <div class="footer-bar">
        <span class="muted">{{ $t('nasub.discountGroup.details.saveHint') }}</span>
        <span>
          <el-button @click="visible = false">{{ $t('common.dialogCancel') }}</el-button>
          <el-button type="primary" :disabled="saving" @click="save">{{ $t('nasub.discountGroup.details.save') }}</el-button>
        </span>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import {
  getDiscountGroupDetails, saveDiscountGroupDetails, listChannelTypes, type ChannelTypeItem,
  type DiscountGroupDetailItem, type DiscountGroupItem
} from '@/api/nasub'

/**
 * 折扣分组明细弹窗（分组行内「明细」入口）：行以**启用分类目录为准**
 * （渠道分类页维护，接口拉取），表格恒展开——类型行下直接摊开该分类的
 * 模型清单：组内已设折扣的模型带值在前，模型目录补齐的无折扣项（rate
 * 空，占位「无折扣」）在后；后端清单里若出现目录停用分类的折扣项，补行
 * 追在后面——按类型过滤会把那几笔折扣悄悄吞掉；编辑后整批保存（后保存
 * 者为准：提交的集合就是组内全部折扣项，清掉的折扣保存即移除）。
 */
defineOptions({ name: 'NaSubDiscountGroupDetailDialog' })

const props = defineProps<{ group: DiscountGroupItem | null }>()
const visible = defineModel<boolean>('visible', { default: false })
const emit = defineEmits<{ saved: [] }>()

const { t } = useI18n()

// 分类显示名查目录（name 落库，不进 i18n）；目录没挂着的 value 回退原样
const typeCatalog = ref<ChannelTypeItem[]>([])
const typeLabel = (value: string) =>
  typeCatalog.value.find(ct => ct.value === value)?.name ?? value

interface DetailLine {
  model: string
  // null = 无折扣（不落行）
  rate: number | null
}
interface TypeRow {
  channelType: string
  lines: DetailLine[]
}
const rows = ref<TypeRow[]>([])
const loading = ref(false)
const saving = ref(false)

// 摊平后的表行：类型行后直接跟模型行（模型行持 line 引用，改 rate 即改 rows）
interface FlatRow {
  key: string
  kind: 'type' | 'line' | 'empty'
  channelType: string
  model?: string
  line?: DetailLine
  setCount?: number
  total?: number
}
const flatRows = computed<FlatRow[]>(() =>
  rows.value.flatMap(r => [
    {
      key: `t:${r.channelType}`,
      kind: 'type',
      channelType: r.channelType,
      setCount: r.lines.filter(l => l.rate !== null).length,
      total: r.lines.length
    },
    ...r.lines.length
      ? r.lines.map(l => ({
        key: `l:${r.channelType}:${l.model}`,
        kind: 'line' as const,
        channelType: r.channelType,
        model: l.model,
        line: l
      }))
      : [{ key: `e:${r.channelType}`, kind: 'empty' as const, channelType: r.channelType }]
  ])
)

const rowClass = ({ row }: { row: FlatRow }) => `row-${row.kind}`

async function load() {
  if (!props.group) return
  loading.value = true
  try {
    const [res, typeRes] = await Promise.all([
      getDiscountGroupDetails(props.group.id),
      listChannelTypes()
    ])
    typeCatalog.value = typeRes.data ?? []
    const items = res.data.items ?? []
    // 启用分类行打底；后端清单里若出现目录停用分类的折扣项，补行追在
    // 后面——按类型过滤会把那几笔折扣悄悄吞掉
    const enabled = typeCatalog.value.filter(ct => ct.enabled).map(ct => ct.value)
    const known = new Set(enabled)
    const extra: string[] = []
    for (const i of items) {
      if (!known.has(i.channelType) && !extra.includes(i.channelType)) extra.push(i.channelType)
    }
    const linesOf = (ct: string) =>
      items
        .filter((i: DiscountGroupDetailItem) => i.channelType === ct)
        .map(i => ({ model: i.model, rate: i.rate }))
    rows.value = [
      ...enabled.map(ct => ({ channelType: ct, lines: linesOf(ct) })),
      ...extra.map(ct => ({ channelType: ct, lines: linesOf(ct) }))
    ]
  } finally {
    loading.value = false
  }
}

// immediate：以 visible=true 就地挂载（父组件行内渲染）也能首拉
watch(visible, v => {
  if (v) void load()
}, { immediate: true })

function clearRate(line: DetailLine) {
  line.rate = null
}

// ---- 保存：整批提交（只收设了折扣的项；后保存者为准，未出现的组合即被清除）----
async function save() {
  if (!props.group) return
  saving.value = true
  try {
    const items = rows.value.flatMap(r =>
      r.lines
        .filter(l => l.rate !== null)
        .map(l => ({ channelType: r.channelType, model: l.model, rate: l.rate as number }))
    )
    await saveDiscountGroupDetails(props.group.id, items)
    ElMessage.success(t('nasub.discountGroup.details.saveOk'))
    visible.value = false
    emit('saved')
  } finally {
    saving.value = false
  }
}

// 行清单给测试留一个口（数据在 open 时已全部装进 rows）
defineExpose({ rows })
</script>

<style lang="scss" scoped>
.muted { color: var(--el-text-color-secondary); }

.details-table {
  :deep(.el-input-number) { width: 110px; }

  // 类型行打底色与模型行区分（恒展开表里的分组把手）
  :deep(.el-table__row.row-type) .el-table__cell { background: var(--el-fill-color-light); }
  :deep(.row-type) .type-name { font-weight: 600; }

  :deep(.row-line) .line-model {
    display: inline-block;
    max-width: 100%;
    padding-left: 24px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    vertical-align: bottom;
  }

  :deep(.row-empty) .type-empty { font-size: 12px; padding-left: 24px; }
}

.rate-line {
  display: flex;
  align-items: center;
  gap: 12px;
}

.hints {
  margin-top: 8px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.footer-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;

  .muted { font-size: 12px; }
}
</style>
