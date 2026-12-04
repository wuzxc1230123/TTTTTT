<template>
  <PageContainer>
    <el-row :gutter="16">
      <!-- 母表：供应商类型（渠道类型目录 + 白名单状态） -->
      <el-col :span="8" :xs="24">
        <el-card shadow="never">
          <template #header>
            <div class="panel-header">
              <span>{{ $t('nasub.typeModels.typeList') }}</span>
              <span class="form-hint">{{ $t('nasub.typeModels.groupedHint') }}</span>
            </div>
          </template>
          <el-table
            ref="typeTable"
            :data="typeRows"
            row-key="id"
            highlight-current-row
            @current-change="onCurrentChange"
          >
            <el-table-column :label="$t('nasub.typeModels.type')" min-width="110">
              <template #default="{ row }">
                <div class="type-cell">
                  <span>{{ row.name }}</span>
                  <el-tag v-if="row.grouped" size="small" type="warning" disable-transitions>
                    {{ $t('nasub.channelGroups.title') }}
                  </el-tag>
                </div>
              </template>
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

      <!-- 子表：所选类型的模型清单。users 列表同款 ProTable（搜索卡片 +
           表格卡片）；每个改动即时落库，没有草稿也没有保存按钮 -->
      <el-col :span="16" :xs="24">
        <ProTable :table="table" row-key="name" selection :actions-width="120">
          <template #search>
            <el-form-item :label="$t('nasub.typeModels.model')">
              <el-input v-model="table.query.name" clearable />
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button
              v-permisaction="['nasub:type-models:edit']"
              type="primary"
              @click="openAdd"
            >{{ $t('common.add') }}</el-button>
            <el-button
              v-permisaction="['nasub:type-models:edit']"
              type="danger"
              plain
              :disabled="table.multiple"
              @click="batchRemove"
            >{{ $t('nasub.typeModels.batchDelete') }}</el-button>
            <!-- 当前类型随工具条展示（左侧高亮行之外，右栏也自明身份） -->
            <span class="panel-title">{{ current?.name }}</span>
            <el-tag v-if="current" size="small" type="info" disable-transitions>
              {{ t(`nasub.templates.category.${current.category}`) }}
            </el-tag>
          </template>

          <el-table-column :label="$t('nasub.typeModels.model')" prop="name" min-width="200" show-overflow-tooltip />

          <template #actions="{ row }">
            <el-button
              v-permisaction="['nasub:type-models:edit']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
            <el-button
              v-permisaction="['nasub:type-models:edit']"
              link
              type="danger"
              @click="removeRow(row)"
            >{{ $t('nasub.typeModels.remove') }}</el-button>
          </template>

          <template #empty>
            <div class="form-hint">{{ $t('nasub.typeModels.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 新增模型：逗号分隔批量；确定即落库（首次需 proof 验证） -->
    <el-dialog
      v-model="add.visible"
      :title="$t('nasub.typeModels.addTitle')"
      width="440px"
      :close-on-click-modal="false"
    >
      <el-form :model="add.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.typeModels.model')" required>
          <el-input
            v-model="add.model.names"
            :placeholder="$t('nasub.typeModels.addPh')"
            @keyup.enter="confirmAdd"
          />
          <!-- 确定键为何不可点：输入了内容但不合法时当面说清 -->
          <div v-if="add.model.names.trim() && !addReady" class="form-hint hint-bad">
            {{ $t('nasub.typeModels.modelInvalid') }}
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="add.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="persisting" :disabled="!addReady" @click="confirmAdd">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- 修改模型（就地改名）：重名/空白拦在确定键上，确定即落库 -->
    <el-dialog
      v-model="edit.visible"
      :title="$t('nasub.typeModels.editTitle')"
      width="440px"
      :close-on-click-modal="false"
    >
      <el-form :model="edit.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.typeModels.model')" required>
          <el-input v-model="edit.model.name" @keyup.enter="confirmEdit" />
          <div v-if="editDup" class="form-hint hint-bad">{{ $t('nasub.typeModels.editDup') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="edit.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="persisting" :disabled="!editReady" @click="confirmEdit">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- proof 弹窗（改动落库前）：会话窗口内复用，见 composables/useProof -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useProof, useTable } from '@/composables'
import type { ApiResponse, PageResult } from '@/types/api'
import { CHANNEL_TYPE_CATALOG, PROVIDER_CATEGORY_ORDER, type ProviderCategory } from '@/constants/nasubChannelTypes'
import { listTypeModels, listChannelGroups, saveTypeModels } from '@/api/nasub'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubTypeModels' })

const { t } = useI18n()

// ── 母表行：目录类型 + 白名单状态（null = 未配置，模板不限） ─────
interface TypeRow {
  id: number
  name: string
  category: ProviderCategory
  models: string[] | null
  grouped: boolean
}

const whitelist = ref(new Map<number, string[]>())
const groupedTypes = ref(new Set<number>())

async function load() {
  const res = await listTypeModels()
  const map = new Map<number, string[]>()
  for (const item of res.data ?? []) {
    map.set(item.channelType, item.models.split(',').map(s => s.trim()).filter(Boolean))
  }
  whitelist.value = map
  // 已入组类型的可选模型由分组的范围接管（本页清单不再生效），仅作标记
  try {
    const res = await listChannelGroups()
    groupedTypes.value = new Set((res.data ?? []).map(g => g.channelType))
  } catch {
    groupedTypes.value = new Set()
  }
}

const typeRows = computed<TypeRow[]>(() =>
  PROVIDER_CATEGORY_ORDER.flatMap(category =>
    CHANNEL_TYPE_CATALOG.filter(ty => ty.category === category).map(ty => ({
      id: ty.id, name: ty.name, category,
      models: whitelist.value.get(ty.id) ?? null,
      grouped: groupedTypes.value.has(ty.id)
    }))
  )
)

// ── 选中与当前清单：改动即时落库，左边换行即换清单 ────────────────
const typeTable = ref()
const currentId = ref(CHANNEL_TYPE_CATALOG[0]?.id ?? 0)
// 当前类型的清单：表格数据的唯一来源，落库成功后随白名单一起刷新
const models = ref<string[]>([])

const current = computed(() => typeRows.value.find(r => r.id === currentId.value))

function syncModels() {
  models.value = [...(whitelist.value.get(currentId.value) ?? [])]
}

// ── 子表（ProTable）：清单在前端，接口按查询词过滤后切页——表格的
//    搜索/分页/勾选/加载态全部由 ProTable 驱动，与本页其余部分无异 ──
const table = useTable<{ name: string }, { name?: string }>({
  api: async q => {
    const kw = (q.name || '').trim().toLowerCase()
    const list = models.value.filter(n => !kw || n.toLowerCase().includes(kw))
    const start = (q.pageIndex - 1) * q.pageSize
    return {
      data: {
        list: list.slice(start, start + q.pageSize).map(n => ({ name: n })),
        count: list.length
      }
    } as ApiResponse<PageResult<{ name: string }>>
  },
  idKey: 'name',
  defaultQuery: () => ({ name: undefined }),
  immediate: false
})

async function onCurrentChange(row: TypeRow | null) {
  if (!row || row.id === currentId.value) return
  currentId.value = row.id
  syncModels()
  // 换类型即换清单：回到第一页，上一型的筛选词不再有意义
  await table.search()
}

// ── 落库：写接口只有全量保存一种，每个改动即时提交新清单。proof 的
//    会话窗口内连续改动只输一次密码（composables/useProof） ─────────
const persisting = ref(false)

// 后端拒绝空清单（「解除限制」已下线）：删空就地拦下，不去碰接口
function ensureNotAllRemoved(count: number) {
  if (count >= models.value.length) {
    ElMessage.warning(t('nasub.typeModels.lastModel'))
    return false
  }
  return true
}

async function persist(list: string[], token: string) {
  persisting.value = true
  try {
    await saveTypeModels(currentId.value, { models: list.join(',') }, token)
    // 换掉整张白名单触发母表计数刷新，再同步当前清单、重查当前页
    const next = new Map(whitelist.value)
    next.set(currentId.value, [...list])
    whitelist.value = next
    syncModels()
    // 删到当前页超出末页时拨回第一页（useTable 不管页码越界）
    const maxPage = Math.max(1, Math.ceil(list.length / table.query.pageSize))
    if (table.query.pageIndex > maxPage) table.query.pageIndex = maxPage
    await table.getList()
  } finally {
    persisting.value = false
  }
}

// proof（typemodels.save）：窗口内有缓存令牌时 withProof 直接执行，
// 否则弹密码窗——连续改动只输一次密码（composables/useProof）
const { proof, withProof, proofRun } = useProof('typemodels.save')

// ── 子表操作：新增/编辑走弹窗，移除与批量删除先确认再落库 ─────────

// 新增（逗号分隔批量）
const add = reactive({ visible: false, model: { names: '' }})

const addParts = computed(() =>
  add.model.names.split(',').map(s => s.trim()).filter(Boolean))

// 确定键常备禁用（users 弹窗模式）：名字为空或带空白时不可提交，
// 而不是提交后再弹错误——错误在输入时就写在键上
const addReady = computed(() =>
  addParts.value.length > 0 && addParts.value.every(n => !/\s/.test(n)))

const openAdd = () => {
  add.model.names = ''
  add.visible = true
}

function confirmAdd() {
  if (!addReady.value) return
  const names = addParts.value
  const addedNames: string[] = []
  const dups: string[] = []
  for (const n of names) {
    if (!models.value.includes(n)) {
      addedNames.push(n)
    } else {
      dups.push(n)
    }
  }
  if (dups.length > 0) {
    ElMessage.warning(t('nasub.typeModels.addDup', { names: dups.join(', ') }))
  }
  if (addedNames.length === 0) return
  withProof(async token => {
    await persist([...models.value, ...addedNames], token)
    ElMessage.success(t('nasub.typeModels.addOk', { n: addedNames.length }))
    add.visible = false
  })
}

// 修改（就地改名，保持原位置）：重名与原名都拦在确定键上
const edit = reactive({ visible: false, original: '', model: { name: '' }})

const editDup = computed(() => {
  const name = edit.model.name.trim()
  return name !== edit.original && models.value.includes(name)
})

const editReady = computed(() => {
  const name = edit.model.name.trim()
  return name !== '' && !/[\s,]/.test(name) && !editDup.value
})

const openEdit = (row: { name: string }) => {
  edit.original = row.name
  edit.model.name = row.name
  edit.visible = true
}

function confirmEdit() {
  if (!editReady.value) return
  const name = edit.model.name.trim()
  withProof(async token => {
    await persist(models.value.map(n => (n === edit.original ? name : n)), token)
    ElMessage.success(t('common.editSuccess'))
    edit.visible = false
  })
}

// 移除（单行）：立即生效，先当面确认
async function removeRow(row: { name: string }) {
  if (persisting.value || !ensureNotAllRemoved(1)) return
  try {
    await ElMessageBox.confirm(t('nasub.typeModels.removeConfirm', { name: row.name }), {
      confirmButtonText: t('common.dialogConfirm'),
      cancelButtonText: t('common.dialogCancel'),
      type: 'warning'
    })
  } catch {
    return
  }
  withProof(async token => {
    await persist(models.value.filter(n => n !== row.name), token)
    ElMessage.success(t('nasub.typeModels.removeOk', { name: row.name }))
  })
}

// 批量删除：一次确认删全部勾选（勾选只在当前页，不带出看不见的行）
async function batchRemove() {
  const names = table.selection.map(r => r.name)
  if (names.length === 0 || persisting.value) return
  if (!ensureNotAllRemoved(names.length)) return
  try {
    await ElMessageBox.confirm(t('nasub.typeModels.batchDeleteConfirm', { n: names.length }), {
      confirmButtonText: t('common.dialogConfirm'),
      cancelButtonText: t('common.dialogCancel'),
      type: 'warning'
    })
  } catch {
    return
  }
  const doomed = new Set(names)
  withProof(async token => {
    await persist(models.value.filter(n => !doomed.has(n)), token)
    ElMessage.success(t('nasub.typeModels.batchDeleteOk', { n: names.length }))
  })
}

onMounted(async() => {
  await load()
  syncModels()
  typeTable.value?.setCurrentRow(typeRows.value[0] ?? null)
  await table.search()
})
</script>

<style lang="scss" scoped>
.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

// 工具条里的当前类型名：按钮主次之外的身份标识（ProTable 工具条
// row-reverse 右对齐，markup 越靠后越靠左）
.panel-title {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--el-text-color-regular);
  font-weight: 600;
}

.type-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.hint-bad { color: var(--el-color-danger); }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
</style>
