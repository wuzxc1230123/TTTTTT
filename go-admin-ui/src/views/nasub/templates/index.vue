<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id" :actions-width="150">
          <template #search>
            <el-form-item :label="$t('nasub.templates.name')">
              <el-input v-model="table.query.name" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.templates.pool')">
              <el-select v-model="table.query.poolId" clearable filterable>
                <el-option v-for="p in pools" :key="p.id" :label="`${p.name} (#${p.id})`" :value="p.id" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.templates.status')">
              <el-select v-model="table.query.all" clearable>
                <el-option :label="$t('nasub.templates.enabledOnly')" value="enabled" />
                <el-option :label="$t('nasub.templates.disabledOnly')" value="disabled" />
                <el-option :label="$t('nasub.templates.allItems')" value="all" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button
              v-permisaction="['nasub:templates:add']"
              type="primary"
              @click="openCreate"
            >{{ $t('common.add') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.templates.name')" prop="name" min-width="140" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.templates.type')" min-width="120">
            <template #default="{ row }">
              <el-tag type="info" disable-transitions>{{ typeName(row.channelType) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.templates.pool')" min-width="100">
            <template #default="{ row }">{{ row.poolName || `#${row.poolId}` }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.templates.group')" min-width="100">
            <template #default="{ row }">
              <el-tag type="success" disable-transitions>{{ row.groupName || '—' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.templates.models')" prop="models" min-width="180" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.templates.enabled')" width="90">
            <template #default="{ row }">
              <el-switch
                :model-value="row.enabled"
                :disabled="toggling"
                @change="toggleEnabled(row, $event as boolean)"
              />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button
              v-permisaction="['nasub:templates:edit']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
            <el-popconfirm :title="$t('nasub.templates.deleteConfirm')" :width="360" @confirm="remove(row.id)">
              <template #reference>
                <el-button v-permisaction="['nasub:templates:delete']" link type="danger">
                  {{ $t('common.delete') }}
                </el-button>
              </template>
            </el-popconfirm>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 表单：先选站点和供应商，再出现该类型的动态配置 -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.templates.editTitle') : $t('nasub.templates.addTitle')"
      width="640px"
      :close-on-click-modal="false"
    >
      <el-form :model="form.model" label-width="auto">
        <el-form-item :label="$t('nasub.templates.name')" required>
          <el-input v-model="form.model.name" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.templates.pool')" required>
          <el-select v-model="form.model.poolId" filterable style="width: 100%">
            <el-option
              v-for="p in poolOptions"
              :key="p.id"
              :value="p.id"
              :label="p.accept_new ? `${p.name} (#${p.id})` : `${p.name} (#${p.id}) ${$t('nasub.templates.poolStopped')}`"
              :disabled="!p.accept_new"
            />
          </el-select>
          <div class="form-hint">{{ $t('nasub.templates.poolHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.templates.supplier')" required>
          <el-select v-model="form.model.channelType" filterable style="width: 100%" :disabled="dialectBlocked" @change="onTypeChange">
            <el-option-group v-for="g in typeGroups" :key="g.label" :label="g.label">
              <el-option v-for="t in g.items" :key="t.id" :value="t.id" :label="t.name" />
            </el-option-group>
          </el-select>
          <div v-if="dialectBlocked" class="form-hint">{{ $t('nasub.templates.dialectNoTemplate') }}</div>
        </el-form-item>

        <!-- 动态配置：选了站点和供应商才有 -->
        <template v-if="form.model.poolId > 0 && form.model.channelType > 0">
          <el-divider content-position="left">{{ $t('nasub.templates.dynamicTitle') }}</el-divider>
          <el-form-item :label="$t('nasub.templates.group')" required>
            <el-select v-model="form.model.groupName" :loading="groupsLoading" style="width: 100%">
              <el-option v-for="g in groups" :key="g" :label="g" :value="g" />
            </el-select>
            <div class="form-hint">{{ $t('nasub.templates.groupHint') }}</div>
          </el-form-item>
          <!-- 地址：Azure 的 endpoint 逐资源不同，走上号层随密钥填（baseUrlInChannel） -->
          <el-form-item v-if="!currentType.baseUrlInChannel" :label="$t('nasub.templates.baseUrl')">
            <el-input v-model="form.model.baseUrl" placeholder="https://api.example.com" />
            <div class="form-hint">{{ $t('nasub.templates.baseUrlHint') }}</div>
          </el-form-item>
          <el-form-item v-else :label="$t('nasub.templates.baseUrl')">
            <div class="form-hint">{{ $t('nasub.templates.baseUrlInChannelHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.models')" required>
            <el-input v-model="form.model.models" type="textarea" :rows="2" placeholder="gpt-4o,gpt-4o-mini" />
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.priority')">
            <el-input-number v-model="form.model.priority" :min="0" />
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.weight')">
            <el-input-number v-model="form.model.weight" :min="0" />
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.settleRate')">
            <el-input-number v-model="form.model.settleRate" :min="0" :max="1000" :precision="4" :step="0.1" />
            <div class="form-hint">{{ $t('nasub.templates.settleRateHint') }}</div>
          </el-form-item>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="!ready" @click="save">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- proof 弹窗（保存/开关前） -->
    <el-dialog v-model="proof.visible" :title="$t('nasub.proof.dialogTitle')" width="400px" :close-on-click-modal="false">
      <el-form @submit.prevent>
        <el-form-item :label="$t('nasub.proof.password')">
          <el-input v-model="proof.password" type="password" show-password @keyup.enter="proofRun" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="proof.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="proof.loading" @click="proofRun">{{ $t('nasub.proof.confirm') }}</el-button>
      </template>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { CHANNEL_TYPE_CATALOG, PROVIDER_CATEGORY_ORDER, channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listTemplates, listPools, listPoolGroups, listPoolDialects, addTemplate, updateTemplate, setTemplateStatus, delTemplate, issueProof,
  type TemplateItem, type TemplateControl, type PoolDialect, type PoolView
} from '@/api/nasub'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubTemplates' })

const { t } = useI18n()

// ── 列表（默认仅启用，服务端分页） ───────────────────────────────
const table = useTable<TemplateItem, { name?: string; poolId?: number; all?: string }>({
  api: listTemplates,
  idKey: 'id',
  defaultQuery: () => ({ name: undefined, poolId: undefined, all: 'enabled' })
})

// ── 站点（过滤框用全部；表单里只允许选择启用的） ─────────────────
const pools = ref<PoolView[]>([])
let poolsLoadingOnce: Promise<void> | null = null

/** 站点列表只取一次；打开新建前也会等它就绪，杜绝默认值落在 0 上。 */
function ensurePools() {
  poolsLoadingOnce ??= listPools({ all: 'all', pageIndex: 1, pageSize: 100 })
    .then(res => { pools.value = ((res.data as unknown as { list: PoolView[] }).list) ?? [] })
    .catch(() => { poolsLoadingOnce = null }) // 失败可重试
  return poolsLoadingOnce
}
onMounted(ensurePools)

const poolOptions = computed(() => {
  // 编辑中的模板其站点可能已停收：保留展示但禁选，提示换站点
  const current = form.id ? pools.value.find(p => p.id === form.model.poolId) : undefined
  const enabled = pools.value.filter(p => p.accept_new)
  if (current && !current.accept_new) return [current, ...enabled]
  return enabled
})

// ── 站点类型 → 模板方式：方言注册表下发各类型可选的渠道类型 ────────
const dialects = ref<PoolDialect[]>([])
let dialectsOnce: Promise<void> | null = null

/** 方言清单只取一次（站点类型决定模板方式的唯一数据源）。 */
function ensureDialects() {
  // 失败可重试
  dialectsOnce ??= listPoolDialects()
    .then(res => { dialects.value = (res.data as unknown as PoolDialect[]) ?? [] })
    .catch(() => { dialectsOnce = null })
  return dialectsOnce
}
onMounted(ensureDialects)

// ── 供应商目录（按站点类型过滤，国外/国内大厂分组） ────────────────
const typeName = (id: number) => channelTypeOf(id).name

/** 当前所选供应商的 schema：地址必填性与占位随类型（如 Azure 必填）。 */
const currentType = computed(() => channelTypeOf(form.model.channelType))

// ── 表单 ──────────────────────────────────────────────────────────
const saving = ref(false)
const form = reactive({ visible: false, id: 0, model: blank() })

function blank() {
  return {
    name: '',
    channelType: 0,
    baseUrl: '',
    models: '',
    groupName: '',
    poolId: 0,
    priority: 0,
    weight: 0,
    settleRate: 1
  }
}

/** 当前站点的方言（方言列存在之前的存量站点说 newapi）。 */
const poolDialect = computed(() =>
  pools.value.find(p => p.id === form.model.poolId)?.dialect || 'newapi')

const dialectPolicy = computed(() => dialects.value.find(d => d.id === poolDialect.value))

/** 已退役/未知站点类型（清单已加载但无策略）：不可建模板。 */
const dialectBlocked = computed(() => dialects.value.length > 0 && !dialectPolicy.value)

/** 该站点类型允许的渠道类型；未加载完成前不过滤。 */
const allowedTypes = computed(() => dialectPolicy.value?.channel_types)

const typeGroups = computed(() => PROVIDER_CATEGORY_ORDER.map(key => ({
  label: t(`nasub.templates.category.${key}`),
  items: CHANNEL_TYPE_CATALOG.filter(ty =>
    ty.category === key && (allowedTypes.value === undefined || allowedTypes.value.includes(ty.id)))
})))

// 站点或方言清单变化后，已选供应商不在允许列表里就重置，避免提交被后端拒
watch([poolDialect, allowedTypes], () => {
  const allowed = allowedTypes.value
  if (allowed && form.model.channelType > 0 && !allowed.includes(form.model.channelType)) {
    form.model.channelType = allowed[0] ?? 0
  }
})

const ready = computed(() =>
  form.model.poolId > 0 && form.model.channelType > 0 && !dialectBlocked.value &&
  form.model.name.trim() !== '' &&
  form.model.groupName !== '')

// ── 远端分组：换站点即重取该站点 new-api 的分组列表 ────────────────
const groups = ref<string[]>([])
const groupsLoading = ref(false)

async function loadGroups(poolId: number, keep: string) {
  if (poolId <= 0) { groups.value = []; return }
  groupsLoading.value = true
  try {
    const res = await listPoolGroups(poolId)
    groups.value = (res.data as unknown as string[]) ?? []
    // 编辑保留原值（列表里没有则显示原值待重选）；新建默认第一个
    if (!keep || !groups.value.includes(keep)) {
      form.model.groupName = groups.value[0] ?? ''
    } else {
      form.model.groupName = keep
    }
  } finally {
    groupsLoading.value = false
  }
}

watch(() => form.model.poolId, id => { loadGroups(id, form.id ? form.model.groupName : '') })

// 换供应商即重置渠道配置：地址留空由用户输入（不随供应商联动）、模型、
// 优先级与权重清空重来；分组随站点，不受影响。
function onTypeChange() {
  form.model.baseUrl = ''
  form.model.models = ''
  form.model.priority = 0
  form.model.weight = 0
}

const openCreate = async() => {
  // 站点默认选第一个启用的；列表未就绪先等它，没有可选的直接报错，不留 0 值
  await Promise.all([ensurePools(), ensureDialects()])
  const first = pools.value.find(p => p.accept_new)
  if (!first) {
    ElMessage.error(t('nasub.templates.noPools'))
    return
  }
  form.id = 0
  form.model = blank()
  form.model.poolId = first.id // watch 会取该站点的远端分组并默认第一个
  // 供应商默认该站点类型允许的第一个（同下拉顺序），不留 0 值；地址留空待用户输入
  form.model.channelType = allowedTypes.value?.[0] ?? CHANNEL_TYPE_CATALOG[0]?.id ?? 0
  form.visible = true
}

const openEdit = (row: TemplateItem) => {
  form.id = row.id
  form.model = { ...blank(), name: row.name, channelType: row.channelType, baseUrl: row.baseUrl,
    models: row.models, groupName: row.groupName, poolId: row.poolId,
    priority: row.priority, weight: row.weight, settleRate: row.settleRate || 1 }
  if (row.poolId > 0) loadGroups(row.poolId, row.groupName)
  form.visible = true
}

// ── proof ─────────────────────────────────────────────────────────
const proof = reactive({
  visible: false, password: '', loading: false, token: '',
  after: null as null | (() => void)
})

const withProof = (run: () => void) => {
  proof.password = ''
  proof.token = ''
  proof.after = run
  proof.visible = true
}

const proofRun = async() => {
  proof.loading = true
  try {
    const res = await issueProof({ purpose: 'template.save', password: proof.password })
    proof.token = (res.data as unknown as { proof: string }).proof
    proof.visible = false
    proof.after?.()
  } finally {
    proof.loading = false
  }
}

// ── 保存 / 状态开关 / 删除 ────────────────────────────────────────
function toControl(): TemplateControl {
  const m = form.model
  return {
    name: m.name, channelType: m.channelType, baseUrl: m.baseUrl,
    models: m.models, groupName: m.groupName, poolId: m.poolId,
    priority: m.priority, weight: m.weight, settleRate: m.settleRate
  }
}

const save = () => {
  withProof(async() => {
    saving.value = true
    try {
      if (form.id) {
        await updateTemplate(form.id, toControl(), proof.token)
      } else {
        await addTemplate(toControl(), proof.token)
      }
      ElMessage.success(form.id ? t('common.editSuccess') : t('common.addSuccess'))
      form.visible = false
      await table.getList()
    } finally {
      saving.value = false
    }
  })
}

// 启停开关：先过 proof；期间禁用，失败/取消都回读不错位（同渠道页）
const toggling = ref(false)

const toggleEnabled = (row: TemplateItem, enabled: boolean) => withProof(async() => {
  toggling.value = true
  try {
    await setTemplateStatus(row.id, enabled, proof.token)
    ElMessage.success(enabled ? t('nasub.templates.enableOk') : t('nasub.templates.disableOk'))
  } finally {
    toggling.value = false
    await table.getList()
  }
})

const remove = async(id: number) => {
  await delTemplate(id)
  ElMessage.success(t('common.deleteSuccess'))
  await table.getList()
}
</script>

<style lang="scss" scoped>
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
</style>
