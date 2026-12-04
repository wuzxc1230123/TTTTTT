<template>
  <PageContainer>
    <el-row :gutter="16">
      <!-- 母表：供应商类型（渠道类型目录 + 白名单状态） -->
      <el-col :span="8" :xs="24">
        <el-card shadow="never">
          <template #header>{{ $t('nasub.typeModels.typeList') }}</template>
          <el-table
            ref="typeTable"
            :data="typeRows"
            row-key="id"
            highlight-current-row
            @current-change="onCurrentChange"
          >
            <el-table-column :label="$t('nasub.typeModels.type')" min-width="110">
              <template #default="{ row }">{{ row.name }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.typeModels.models')" width="120" align="center">
              <template #default="{ row }">
                <el-tag v-if="row.models" type="info" disable-transitions>{{ row.models.length }}</el-tag>
                <el-tag v-else type="warning" disable-transitions>{{ $t('nasub.typeModels.unconfigured') }}</el-tag>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>

      <!-- 子表：所选类型的模型清单 -->
      <el-col :span="16" :xs="24">
        <el-card shadow="never">
          <template #header>
            <div class="panel-header">
              <div class="panel-title">
                <span>{{ current?.name }}</span>
                <el-tag v-if="current" size="small" type="info" disable-transitions>
                  {{ t(`nasub.templates.category.${current.category}`) }}
                </el-tag>
              </div>
              <div>
                <el-button
                  v-permisaction="['nasub:type-models:edit']"
                  type="primary"
                  :disabled="!dirty || saving || draft.length === 0"
                  @click="save"
                >{{ $t('common.save') }}</el-button>
              </div>
            </div>
          </template>

          <div class="add-row">
            <el-input
              v-model="addInput"
              :placeholder="$t('nasub.typeModels.addPh')"
              clearable
              @keyup.enter="add"
            />
            <el-button v-permisaction="['nasub:type-models:edit']" @click="add">
              {{ $t('common.add') }}
            </el-button>
          </div>

          <!-- 一型几十个模型起步，找/删某条不该靠肉眼扫 -->
          <div class="toolbar-row">
            <el-input
              v-model="filterText"
              :placeholder="$t('nasub.typeModels.filterPh')"
              clearable
            />
            <span class="model-count">{{ $t('nasub.typeModels.count', { n: draft.length }) }}</span>
          </div>

          <el-table :data="visibleRows" row-key="name" max-height="480">
            <el-table-column :label="$t('nasub.typeModels.model')" prop="name" min-width="220" />
            <el-table-column width="90">
              <template #default="{ row }">
                <el-button
                  v-permisaction="['nasub:type-models:edit']"
                  link
                  type="danger"
                  @click="remove(row.name)"
                >{{ $t('nasub.typeModels.remove') }}</el-button>
              </template>
            </el-table-column>
            <template #empty>
              <div class="form-hint">{{ $t('nasub.typeModels.emptyHint') }}</div>
            </template>
          </el-table>
        </el-card>
      </el-col>
    </el-row>

    <!-- proof 弹窗（保存/解除前）：会话窗口内复用，见 composables/useProof -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useProof } from '@/composables'
import { CHANNEL_TYPE_CATALOG, PROVIDER_CATEGORY_ORDER, type ProviderCategory } from '@/constants/nasubChannelTypes'
import { listTypeModels, saveTypeModels } from '@/api/nasub'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubTypeModels' })

const { t } = useI18n()

// ── 母表行：目录类型 + 白名单状态（null = 未配置，模板不限） ─────
interface TypeRow {
  id: number
  name: string
  category: ProviderCategory
  models: string[] | null
}

const whitelist = ref(new Map<number, string[]>())

async function load() {
  const res = await listTypeModels()
  const map = new Map<number, string[]>()
  for (const item of res.data ?? []) {
    map.set(item.channelType, item.models.split(',').map(s => s.trim()).filter(Boolean))
  }
  whitelist.value = map
}

const typeRows = computed<TypeRow[]>(() =>
  PROVIDER_CATEGORY_ORDER.flatMap(category =>
    CHANNEL_TYPE_CATALOG.filter(ty => ty.category === category).map(ty => ({
      id: ty.id, name: ty.name, category, models: whitelist.value.get(ty.id) ?? null
    }))
  )
)

// ── 选中与草稿：左边换行即换草稿，改动只在保存时落库 ──────────────
const typeTable = ref()
const currentId = ref(CHANNEL_TYPE_CATALOG[0]?.id ?? 0)
const draft = ref<string[]>([])
const dirty = ref(false)
const saving = ref(false)

const current = computed(() => typeRows.value.find(r => r.id === currentId.value))

function syncDraft() {
  draft.value = [...(whitelist.value.get(currentId.value) ?? [])]
  dirty.value = false
  // 换类型即换清单，上一型的筛选词不再有意义
  filterText.value = ''
}

// current-change 在行已切换后才触发：取消丢弃时把高亮行拨回去（拨回
// 不进处理逻辑，靠 reverting 拦一圈）
let reverting = false
async function onCurrentChange(row: TypeRow | null) {
  if (!row || reverting || row.id === currentId.value) return
  if (dirty.value) {
    try {
      await ElMessageBox.confirm(t('nasub.typeModels.unsaved'), {
        confirmButtonText: t('common.dialogConfirm'),
        cancelButtonText: t('common.dialogCancel'),
        type: 'warning'
      })
    } catch {
      reverting = true
      typeTable.value?.setCurrentRow(typeRows.value.find(r => r.id === currentId.value) ?? null)
      await nextTick()
      reverting = false
      return
    }
  }
  currentId.value = row.id
  syncDraft()
}

// ── 子表编辑：加（支持逗号分隔批量）/ 移除 ───────────────────────
const addInput = ref('')

function add() {
  const names = addInput.value.split(',').map(s => s.trim()).filter(Boolean)
  if (names.length === 0) {
    ElMessage.warning(t('nasub.typeModels.addEmpty'))
    return
  }
  if (names.some(n => /\s/.test(n))) {
    ElMessage.error(t('nasub.typeModels.modelInvalid'))
    return
  }
  let added = 0
  const dups: string[] = []
  for (const n of names) {
    if (!draft.value.includes(n)) {
      draft.value.push(n)
      added++
    } else {
      dups.push(n)
    }
  }
  if (added > 0) {
    dirty.value = true
    addInput.value = ''
    ElMessage.success(t('nasub.typeModels.addOk', { n: added }))
  }
  if (dups.length > 0) {
    ElMessage.warning(t('nasub.typeModels.addDup', { names: dups.join(', ') }))
  }
}

function remove(name: string) {
  draft.value = draft.value.filter(n => n !== name)
  dirty.value = true
  ElMessage.success(t('nasub.typeModels.removeOk', { name }))
}

const draftRows = computed(() => draft.value.map(name => ({ name })))

// ── 子表筛选：按子串过滤当前草稿（大小写不敏感），计数仍显示全量 ──
const filterText = ref('')
const visibleRows = computed(() => {
  const q = filterText.value.trim().toLowerCase()
  if (!q) return draftRows.value
  return draftRows.value.filter(r => r.name.toLowerCase().includes(q))
})

// ── proof（typemodels.save）：会话窗口内复用，连续调整类型只输一次密码 ──
const { proof, withProof, proofRun } = useProof('typemodels.save')

// ── 保存（空清单按钮已禁用 + 后端兜底拒绝：「解除限制」已下线） ──
const save = () => withProof(async token => {
  saving.value = true
  try {
    await saveTypeModels(currentId.value, { models: draft.value.join(',') }, token)
    ElMessage.success(t('nasub.typeModels.saveOk'))
    await load()
    syncDraft()
  } finally {
    saving.value = false
  }
})

onMounted(async() => {
  await load()
  typeTable.value?.setCurrentRow(typeRows.value[0] ?? null)
  syncDraft()
})
</script>

<style lang="scss" scoped>
.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.panel-title {
  display: flex;
  align-items: center;
  gap: 8px;
}

.add-row {
  display: flex;
  gap: 8px;
  margin-bottom: 12px;

  .el-input { flex: 1; }
}

.toolbar-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;

  .el-input { flex: 1; }
}

.model-count {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  white-space: nowrap;
}

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
</style>
