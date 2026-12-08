<template>
  <PageContainer>
    <el-row :gutter="16">
      <!-- 母表：渠道类型目录（显示归属分组；点类型联动高亮右侧分组） -->
      <el-col :span="8" :xs="24">
        <el-card shadow="never">
          <template #header>
            <div class="panel-header">
              <span>{{ $t('nasub.channelGroups.typeList') }}</span>
              <span class="form-hint">{{ $t('nasub.channelGroups.typeHint') }}</span>
            </div>
          </template>
          <el-table
            ref="typeTable"
            :data="typeRows"
            row-key="id"
            highlight-current-row
            @current-change="onTypeChange"
          >
            <el-table-column :label="$t('nasub.channelGroups.typeName')" min-width="110">
              <template #default="{ row }">{{ row.name }}</template>
            </el-table-column>
            <el-table-column :label="$t('nasub.channelGroups.groupCol')" width="120" align="center">
              <template #default="{ row }">
                <!-- 有停用分组时显示「启用/总数」（模型配置页同款口径）：
                     停用的分组视同未分组，不能全数计入「N 个分组」 -->
                <el-tag
                  v-if="row.groupCount > 0"
                  :type="row.groupEnabled > 0 ? 'success' : 'info'"
                  disable-transitions
                >
                  {{ row.groupEnabled < row.groupCount
                    ? `${row.groupEnabled}/${row.groupCount}`
                    : t('nasub.channelGroups.groupCount', { n: row.groupCount }) }}
                </el-tag>
                <el-tag v-else type="warning" disable-transitions>{{ $t('nasub.channelGroups.ungrouped') }}</el-tag>
              </template>
            </el-table-column>
            <template #empty>
              <el-empty :description="$t('nasub.channelGroups.emptyTypeHint')" :image-size="60" />
            </template>
          </el-table>
        </el-card>
      </el-col>

      <!-- 子表：渠道分组（ProTable 布局，同 users 页：搜索条 + 工具栏 + 操作列） -->
      <el-col :span="16" :xs="24">
        <ProTable :table="table" row-key="id" selection :paginated="false" :actions-width="80" :row-class-name="linkedRowClass">
          <template #search>
            <el-form-item :label="$t('nasub.channelGroups.name')">
              <el-input v-model="table.query.name" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.channelGroups.status')">
              <el-select v-model="table.query.enabled" clearable>
                <el-option :label="$t('nasub.channelGroups.statusOn')" value="enabled" />
                <el-option :label="$t('nasub.channelGroups.statusOff')" value="disabled" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <!-- 一个类型可挂多个分组：新建始终可用，类型随左侧选中自动带入 -->
            <el-button
              v-permisaction="['nasub:channel-groups:edit']"
              type="primary"
              @click="openCreate"
            >{{ $t('nasub.channelGroups.add') }}</el-button>
            <el-button
              v-permisaction="['nasub:channel-groups:edit']"
              type="primary"
              plain
              :disabled="table.multiple"
              @click="batchSet(true)"
            >{{ $t('nasub.channelGroups.batchEnable') }}</el-button>
            <el-button
              v-permisaction="['nasub:channel-groups:edit']"
              type="warning"
              plain
              :disabled="table.multiple"
              @click="batchSet(false)"
            >{{ $t('nasub.channelGroups.batchDisable') }}</el-button>
            <!-- 当前类型随工具条展示（左侧高亮行之外，右栏也自明身份） -->
            <span class="panel-title">{{ selectedType?.name }}</span>
            <el-tag v-if="selectedType" size="small" type="info" disable-transitions>
              {{ t(`nasub.templates.category.${selectedType.category}`) }}
            </el-tag>
          </template>

          <el-table-column :label="$t('nasub.channelGroups.name')" prop="name" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.channelGroups.rate')" width="110">
            <template #default="{ row }">{{ formatRate(row.settleRate) }}</template>
          </el-table-column>
          <!-- 渠道类型列随列表按选中类型过滤而冗余，不再展示；模型范围
               直接列名字（超宽截断由 show-overflow-tooltip 接管悬停看全量） -->
          <el-table-column :label="$t('nasub.channelGroups.models')" min-width="240" show-overflow-tooltip>
            <template #default="{ row }">
              <span v-if="!row.models" class="form-hint">{{ $t('nasub.channelGroups.modelsUnlimited') }}</span>
              <span v-else>{{ row.models }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channelGroups.status')" width="90">
            <template #default="{ row }">
              <el-switch
                v-permisaction="['nasub:channel-groups:edit']"
                :model-value="row.enabled"
                :disabled="toggling"
                @change="toggle(row, $event as boolean)"
              />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button
              v-permisaction="['nasub:channel-groups:edit']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
          </template>

          <template #empty>
            <el-empty :description="$t('nasub.channelGroups.emptyHint')" />
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.channelGroups.hint') }}</el-alert>

    <!-- 表单（新建/修改）：类型与模型范围联动——选类型带出可选模型 -->
    <el-dialog
      v-model="form.visible"
      :title="form.id
        ? $t('nasub.channelGroups.editTitle', { name: form.name })
        : $t('nasub.channelGroups.addTitle', { type: typeName(form.channelType ?? 0) })"
      width="560px"
      top="6vh"
      append-to-body
      :close-on-click-modal="false"
      :close-on-press-escape="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-form-item :label="$t('nasub.channelGroups.name')" prop="name">
          <!-- show-word-limit 把 40 上限写在框上；红字随输入即时消长 -->
          <el-input v-model="form.name" maxlength="40" show-word-limit />
        </el-form-item>
        <el-form-item :label="$t('nasub.channelGroups.rate')" prop="settleRate">
          <el-input-number v-model="form.settleRate" :min="0.0001" :max="1000" :precision="4" :step="0.1" />
          <div class="form-hint">{{ $t('nasub.channelGroups.rateUnit') }}</div>
        </el-form-item>
        <!-- 渠道类型不在此展示（同模型配置：类型随左侧选中携带，见弹窗标题） -->
        <el-form-item :label="$t('nasub.channelGroups.models')" prop="models">
          <el-select
            v-model="form.models"
            multiple
            filterable
            clearable
            style="width: 100%"
            :disabled="form.channelType == null"
            :placeholder="$t('nasub.channelGroups.modelsPh')"
          >
            <el-option v-for="m in modelOptions" :key="m" :label="m" :value="m" />
          </el-select>
          <div class="form-hint">{{ $t('nasub.channelGroups.modelsHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="saving" @click="save">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 停用确认：名下还在跑的渠道 + 可选的级联停用（不勾 = 只挡新上号） -->
    <DisableConfirmDialog v-model:visible="disabling" :targets="disableTargets" @done="table.getList()" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import DisableConfirmDialog from '@/components/nasub/DisableConfirmDialog.vue'
import { useTable } from '@/composables'
import { CHANNEL_TYPE_CATALOG, PROVIDER_CATEGORY_ORDER, channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listChannelGroups, createChannelGroup, updateChannelGroup, setChannelGroupStatus,
  listTypeModels, type ChannelGroupItem, type DisableTarget
} from '@/api/nasub'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubChannelGroups' })

const { t } = useI18n()

const typeName = (id: number) => channelTypeOf(id).name

// ── 数据：分组清单（ProTable/useTable，users 页同款） + 类型白名单 ──
// 与模型配置同构：右侧只显示**左侧选中类型**的分组（未分组 = 空表）。
// 后端整表返回（分组数 ≤ 类型数）：paginated=false 不发分页键；
// 类型过滤 + 名称/启停都在前端做——清单小，不值得后端加参数。
// allGroups 保留全量：左侧「所属分组」列与占用判断不能跟着右侧过滤走。
const allGroups = ref<ChannelGroupItem[]>([])
const table = useTable<ChannelGroupItem, { name?: string; enabled?: string }>({
  api: async q => {
    const res = await listChannelGroups()
    allGroups.value = res.data ?? []
    let rows = allGroups.value.filter(r => r.channelType === selectedTypeId.value)
    if (q.name) {
      const kw = q.name.toLowerCase()
      rows = rows.filter(r => r.name.toLowerCase().includes(kw))
    }
    if (q.enabled === 'enabled') rows = rows.filter(r => r.enabled)
    if (q.enabled === 'disabled') rows = rows.filter(r => !r.enabled)
    return { ...res, data: rows }
  },
  idKey: 'id',
  paginated: false,
  immediate: false,
  defaultQuery: () => ({ name: undefined, enabled: 'enabled' })
})

// 各类型的可选项 = 类型白名单去掉停用模型（「可选模型」页只停用不删除，
// 停用即退出该类型的可选范围）：分组范围的下拉选项与回填剪枝共用这张表
const typeModels = ref(new Map<number, string[]>())

async function loadTypeModels() {
  try {
    const res = await listTypeModels()
    const map = new Map<number, string[]>()
    for (const item of res.data ?? []) {
      const off = new Set(item.disabled.split(',').map(s => s.trim()).filter(Boolean))
      map.set(item.channelType, item.models.split(',').map(s => s.trim()).filter(n => n && !off.has(n)))
    }
    typeModels.value = map
  } catch {
    typeModels.value = new Map()
  }
}

// 全量分组：类型 → 挂在它名下的分组（可多个）——左侧计数列的数据源，
// 不随右侧的类型过滤走
const groupsOfType = computed(() => {
  const map = new Map<number, ChannelGroupItem[]>()
  for (const g of allGroups.value) {
    const list = map.get(g.channelType)
    if (list) list.push(g)
    else map.set(g.channelType, [g])
  }
  return map
})

const typeRows = computed(() =>
  PROVIDER_CATEGORY_ORDER.flatMap(category =>
    CHANNEL_TYPE_CATALOG.filter(ty => ty.category === category).map(ty => {
      const list = groupsOfType.value.get(ty.id) ?? []
      return {
        id: ty.id, name: ty.name, category,
        groupCount: list.length,
        groupEnabled: list.filter(g => g.enabled).length
      }
    })
  )
)

const formatRate = (v: number) => String(Number(v.toFixed(4)))

// ── 左右联动：点类型切换右栏清单（模型配置同款） ──────────────────
const typeTable = ref()
const selectedTypeId = ref(0)

// 左侧当前选中类型（工具条身份标识与联动过滤同源）
const selectedType = computed(() => typeRows.value.find(r => r.id === selectedTypeId.value))

async function onTypeChange(row: { id: number } | null) {
  // 同 id 守卫：search 回填 rows 后 el-table 会重发 current-change，
  // 不拦就是「查询→刷新行→再查询」的请求循环（type-models 同款守卫）
  if (!row || row.id === selectedTypeId.value) return
  selectedTypeId.value = row.id
  // 换类型即换清单（模型配置同款）：重查到该类型的分组，筛选词一并重置
  await table.search()
}

const linkedRowClass = ({ row }: { row: ChannelGroupItem }) =>
  row.channelType === selectedTypeId.value ? 'is-linked' : ''

// ── 表单（新建/修改）：改动只在确认时落库 ─────────────────────────
// 渠道类型随左侧选中自动带入（参考模型配置），弹窗内不再手选；编辑时即
// 该分组绑定的类型，换类型 = 删组重建
const form = reactive({ visible: false, id: 0, name: '', channelType: null as number | null, settleRate: 1, models: [] as string[] })
const formRef = ref<FormInstance>()

/**
 * 与 pools 页同款的红字校验：触发器统一 ['blur', 'change']，上一轮的红字
 * 随修正即时消失。原来校验是提交时 toast——错一次只看见一句、改完才知道
 * 对没对，就地红字对齐全站表单的反馈形态。
 */
const rules = computed<FormRules>(() => ({
  name: [
    { required: true, message: t('nasub.channelGroups.nameRequired'), trigger: ['blur', 'change'] },
    { max: 40, message: t('nasub.channelGroups.nameTooLong'), trigger: ['blur', 'change'] }
  ],
  settleRate: [
    {
      required: true,
      validator: (_rule, value: number, callback) => {
        callback(value == null || value <= 0 ? new Error(t('nasub.channelGroups.rateInvalid')) : undefined)
      },
      trigger: ['blur', 'change']
    }
  ],
  models: [
    { required: true, type: 'array', min: 1, message: t('nasub.channelGroups.modelsRequired'), trigger: 'change' }
  ]
}))

// 打开编辑时的分组折扣原值：改价即重置（作废该组全部特殊折扣），保存前
// 据此判断要不要弹确认
let editRate = 1

// 模型范围可选项 = 所选类型的白名单（「可选模型」页配置），随类型联动
const modelOptions = computed(() => (form.channelType != null ? typeModels.value.get(form.channelType) : null) ?? [])

// 换类型即换可选清单：已选模型里不在白名单内的随手清掉，避免存进校验必拒的值。
// 只盯 channelType（models 的变化不需要响应）；回写仅在真的滤掉了内容时发生——
// 无条件回写新数组会自触发 deep watch 无限递归，把整页的响应式更新打死。
watch(() => form.channelType, typeId => {
  if (typeId == null) return
  const allowed = typeModels.value.get(typeId)
  if (!allowed) return
  const kept = form.models.filter(m => allowed.includes(m))
  if (kept.length !== form.models.length) form.models = kept
})

const openCreate = () => {
  form.id = 0
  form.name = ''
  form.channelType = selectedTypeId.value
  form.settleRate = 1
  form.models = []
  form.visible = true
  void nextTick(() => formRef.value?.clearValidate())
}

const openEdit = (row: ChannelGroupItem) => {
  form.id = row.id
  form.name = row.name
  form.channelType = row.channelType
  form.settleRate = row.settleRate
  form.models = row.models ? row.models.split(',').map(s => s.trim()).filter(Boolean) : []
  editRate = row.settleRate
  form.visible = true
  void nextTick(() => formRef.value?.clearValidate())
}

const saving = ref(false)

const save = async() => {
  if (formRef.value && !(await formRef.value.validate().then(() => true, () => false))) return
  // 显式兜底（与 rules 同口径）：个别环境拿不到表单实例时也别把非法值送出去
  if (!form.name.trim() || form.name.trim().length > 40 || form.channelType == null ||
    form.settleRate == null || form.settleRate <= 0 || form.models.length === 0) return
  // 类型随左侧选中携带（弹窗打开即有值），这里只为收窄 null；
  // 收窄过的值提到闭包外（form 是响应式对象，闭包内窄化失效）
  const channelType = form.channelType
  if (channelType == null) return
  // 改价即重置：后端会在同事务里作废该分组全部已通过的特殊折扣申请（全员
  // 回落新分组价）——动的是所有用户的现价，确认框明示后果再放行。
  const rateChanged = form.id > 0 && form.settleRate !== editRate
  const body = { name: form.name, channelType, settleRate: form.settleRate, models: form.models.join(',') }
  const run = () => {
    void (async() => {
      saving.value = true
      try {
        if (form.id) {
          await updateChannelGroup(form.id, body)
        } else {
          await createChannelGroup(body)
        }
        ElMessage.success(t('nasub.channelGroups.saveOk'))
        form.visible = false
        await table.getList()
      } finally {
        saving.value = false
      }
    })()
  }
  if (rateChanged) {
    void ElMessageBox.confirm(t('nasub.channelGroups.rateChangeWarn'), t('nasub.channelGroups.rateChangeTitle'), {
      type: 'warning',
      confirmButtonClass: 'el-button--danger'
    }).then(run).catch(() => undefined)
    return
  }
  run()
}

// ── 批量启停（勾选行；已在目标态的行跳过） ─────────────────────────
// 逐条计数而非整批中止：此前中途一条失败会把余下条目静默跳过且无任何汇总。
const batchSet = (enabled: boolean) => {
  const targets = table.selectedIds.filter((id): id is number => typeof id === 'number' && allGroups.value.some(r => r.id === id && r.enabled !== enabled))
  if (targets.length === 0) return
  // 批量停用先过确认弹窗：把这些分组名下还在跑的渠道摆出来，级联停用是
  // 勾选后的显式决定；批量启用照旧直接跑
  if (!enabled) {
    disableTargets.value = allGroups.value
      .filter(r => targets.includes(r.id))
      .map(r => ({ kind: 'group', id: r.id, name: r.name }))
    disabling.value = true
    return
  }
  void (async() => {
    toggling.value = true
    try {
      let ok = 0
      let fail = 0
      for (const id of targets) {
        try {
          await setChannelGroupStatus(id, enabled)
          ok++
        } catch {
          fail++
        }
      }
      if (fail > 0) {
        ElMessage.warning(t('nasub.channelGroups.batchPartial', { ok, fail }))
      } else {
        ElMessage.success(enabled ? t('nasub.channelGroups.batchEnableOk', { n: targets.length }) : t('nasub.channelGroups.batchDisableOk', { n: targets.length }))
      }
    } finally {
      toggling.value = false
      await table.getList()
    }
  })()
}

// ── 启用/禁用（期间禁用开关，失败/取消都回读不错位） ───────────────
const toggling = ref(false)
// 停用确认弹窗（见 DisableConfirmDialog）：单个开关与批量停用共用
const disabling = ref(false)
const disableTargets = ref<DisableTarget[]>([])

const toggle = async(row: ChannelGroupItem, enabled: boolean) => {
  if (!enabled) {
    disableTargets.value = [{ kind: 'group', id: row.id, name: row.name }]
    disabling.value = true
    return
  }
  toggling.value = true
  try {
    await setChannelGroupStatus(row.id, enabled)
    ElMessage.success(enabled ? t('nasub.channelGroups.enableOk') : t('nasub.channelGroups.disableOk'))
  } finally {
    toggling.value = false
    await table.getList()
  }
}

onMounted(() => {
  loadTypeModels()
  // 母表默认选中第一行（联动高亮的初值）；分组清单由 useTable 首载
  nextTick(() => typeTable.value?.setCurrentRow(typeRows.value[0] ?? null))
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

.form-hint {
  font-weight: normal;
}

.hint {
  margin-top: 12px;
}

:deep(.is-linked) {
  --el-table-tr-bg-color: var(--el-color-primary-light-9);
}
</style>
