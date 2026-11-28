<template>
  <el-row :gutter="16">
    <el-col :span="24" :xs="24">
      <ProTable :table="table" row-key="id" :actions-width="220">
        <template #search>
          <el-form-item :label="$t('nasub.templates.name')">
            <el-input v-model="table.query.name" clearable />
          </el-form-item>
          <!-- 弹窗场景固定了站点：站点过滤与站点列都不再出现 -->
          <el-form-item v-if="!poolId" :label="$t('nasub.templates.pool')">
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
        <el-table-column v-if="!poolId" :label="$t('nasub.templates.pool')" min-width="100">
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
          <!-- 复制 = 预填全部可复制字段强制走新建（创建权限），代理密文不复制 -->
          <el-button
            v-permisaction="['nasub:templates:add']"
            link
            type="primary"
            @click="openCopy(row)"
          >{{ $t('nasub.templates.copy') }}</el-button>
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

  <!-- 表单：先选站点和渠道类型，其余配置收进四个 Tab（参考 new-api 渠道
       编辑页的分页格式）：基础配置 / 路由与映射 / 请求与响应 / 测试与运维。
       JSON 透传字段直接编辑 JSON（等宽字体 + 一键格式化），保存前就地
       校验、非法即拦下并跳到对应 Tab。
       append-to-body：本面板会被嵌进站点管理的弹窗里，内层弹窗必须挂到
       body 才能盖住外层。 -->
  <el-dialog
    v-model="form.visible"
    :title="form.id ? $t('nasub.templates.editTitle') : $t('nasub.templates.addTitle')"
    width="960px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="tpl-dialog"
  >
    <el-form :model="form.model" label-width="auto">
      <el-form-item :label="$t('nasub.templates.name')" required>
        <el-input v-model="form.model.name" maxlength="128" />
      </el-form-item>
      <el-form-item :label="$t('nasub.templates.pool')" required>
        <!-- 号池自动选定后锁定：模板与站点绑定创建（设计 B3 修订——站点
             钉死），为其他站点建模板走该站点「渠道模板」入口 -->
        <el-select v-model="form.model.poolId" disabled style="width: 100%">
          <el-option
            v-for="p in poolOptions"
            :key="p.id"
            :value="p.id"
            :label="p.accept_new ? (p.reason ? `${p.name} (#${p.id}) ${$t('nasub.templates.poolDisabled')}` : `${p.name} (#${p.id})`) : `${p.name} (#${p.id}) ${$t('nasub.templates.poolStopped')}`"
            :disabled="!p.accept_new || !!p.reason"
          />
        </el-select>
        <div class="form-hint">{{ $t('nasub.templates.poolLockedHint') }}</div>
      </el-form-item>
      <el-form-item :label="$t('nasub.templates.supplier')" required>
        <!-- 编辑态锁定渠道类型：类型决定地址/密钥/模型的整套口径，改类型
             等于换一种渠道，须走新建（或复制） -->
        <el-select v-model="form.model.channelType" filterable style="width: 100%" :disabled="dialectBlocked || form.id > 0" @change="onTypeChange">
          <el-option-group v-for="g in typeGroups" :key="g.label" :label="g.label">
            <el-option v-for="t in g.items" :key="t.id" :value="t.id" :label="t.name" />
          </el-option-group>
        </el-select>
        <div v-if="dialectBlocked" class="form-hint">{{ $t('nasub.templates.dialectNoTemplate') }}</div>
      </el-form-item>

      <!-- 配置主体：选了站点和渠道类型才出现；四个 Tab 分区（new-api 格式）。
           JSON 字段非法时保存被拦，并自动跳到对应 Tab。 -->
      <el-tabs v-if="form.model.poolId > 0 && form.model.channelType > 0" v-model="activeTab" class="tpl-tabs">
        <!-- 基础配置：分组 / 地址 / 模型 / 调度 / 结算折扣 -->
        <el-tab-pane :label="$t('nasub.templates.tabBasic')" name="basic">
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
            <!-- 配置了「可选模型」的类型：多选且只能选白名单内的；未配置仍自由填写 -->
            <el-select
              v-if="typeOptions"
              v-model="modelsValue"
              multiple
              filterable
              :reserve-keyword="false"
              style="width: 100%"
            >
              <el-option v-for="m in typeOptions" :key="m" :label="m" :value="m" />
            </el-select>
            <el-input v-else v-model="form.model.models" type="textarea" :rows="2" placeholder="gpt-4o,gpt-4o-mini" />
            <div v-if="typeOptions" class="form-hint">{{ $t('nasub.templates.modelsFromWhitelist') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.priority')">
            <el-input-number v-model="form.model.priority" :min="0" />
            <div class="form-hint">{{ $t('nasub.templates.priorityHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.weight')">
            <el-input-number v-model="form.model.weight" :min="0" />
            <div class="form-hint">{{ $t('nasub.templates.weightHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.settleRate')">
            <!-- 快捷值 + 实时预览：把"0–1000、0 视为 1"的折扣语义变成看得见的金额 -->
            <div class="rate-row">
              <el-input-number v-model="form.model.settleRate" :min="0" :max="1000" :precision="4" :step="0.1" />
              <el-button v-for="v in rateQuickValues" :key="v" link size="small" class="rate-quick" @click="form.model.settleRate = v">
                {{ v }}
              </el-button>
            </div>
            <div class="form-hint">{{ $t('nasub.templates.settleRateHint') }}</div>
            <div class="form-hint rate-preview">{{ $t('nasub.templates.ratePreview', { payable: ratePreview }) }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 路由与映射：模型重定向 + 类型附加（Azure API 版本为纯文本 /
             Vertex 部署地区为 JSON 代码），全部代码编辑器 + 一键示例 -->
        <el-tab-pane :label="$t('nasub.templates.tabRouting')" name="routing">
          <el-form-item :label="$t('nasub.templates.modelMapping')">
            <CodeJsonEditor
              v-model="form.model.modelMapping"
              :rows="4"
              :templates="mmTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.modelMappingHint') }}</div>
          </el-form-item>
          <el-form-item v-if="showOther && !isVertexType" :label="otherLabel">
            <el-input v-model="form.model.other" :placeholder="otherPlaceholder" />
            <div class="form-hint">{{ otherHint }}</div>
          </el-form-item>
          <el-form-item v-if="isVertexType" :label="otherLabel">
            <CodeJsonEditor
              v-model="form.model.other"
              :rows="4"
              :templates="regionTemplates"
            />
            <div class="form-hint">{{ otherHint }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 请求与响应：状态码映射 / 参数覆盖 / 请求头覆盖（JSON 代码 +
             一键示例，对齐 new-api） -->
        <el-tab-pane :label="$t('nasub.templates.tabReqRes')" name="reqres">
          <el-form-item :label="$t('nasub.templates.statusCodeMapping')">
            <CodeJsonEditor
              v-model="form.model.statusCodeMapping"
              :rows="4"
              :templates="scmTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.statusCodeMappingHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.paramOverride')">
            <CodeJsonEditor
              v-model="form.model.paramOverride"
              :rows="4"
              :templates="paramTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.paramOverrideHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.headerOverride')">
            <CodeJsonEditor
              v-model="form.model.headerOverride"
              :rows="4"
              :templates="hoTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.headerOverrideHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 测试与运维：自动禁用 / RPM 基线 / 出口代理。标签已从模板表单
             下线。模板基线在上号时被请求逐字段覆盖（请求值优先、缺的补底）；
             代理是创建/测试该模板渠道时的 HTTP 出口，密文存储且不回显；
             RPM 基线进渠道 setting（供应商未启用时垫底）。 -->
        <el-tab-pane :label="$t('nasub.templates.tabOps')" name="ops">
          <el-form-item :label="$t('nasub.templates.autoBan')">
            <el-switch v-model="form.model.autoBan" />
            <div class="form-hint">{{ $t('nasub.templates.autoBanHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.rpmTitle')">
            <div class="rpm-baseline">
              <el-input-number v-model="form.model.rpmLimit" :min="0" :max="1000000" :step="100" controls-position="right" />
              <el-input-number v-model="form.model.rpmRamp" :min="0" :max="60" controls-position="right" />
            </div>
            <div class="form-hint">{{ $t('nasub.upload.rpmCapHint') }}{{ ' ' }}{{ $t('nasub.upload.rpmRampHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.proxyUrl')">
            <el-input
              v-model="form.model.proxyUrl"
              type="password"
              show-password
              :disabled="form.model.proxyClear"
              :placeholder="form.hasProxy ? $t('nasub.templates.proxyConfigured') : $t('nasub.templates.proxyPlaceholder')"
            />
            <el-checkbox v-if="form.hasProxy" v-model="form.model.proxyClear" class="proxy-clear">
              {{ $t('nasub.templates.proxyClear') }}
            </el-checkbox>
            <div class="form-hint">{{ $t('nasub.templates.proxyUrlHint') }}</div>
          </el-form-item>
        </el-tab-pane>
      </el-tabs>
    </el-form>
    <template #footer>
      <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :disabled="!ready" @click="save">{{ $t('nasub.templates.saveTpl') }}</el-button>
    </template>
  </el-dialog>

  <!-- proof 弹窗（保存/开关前）：会话窗口内复用，见 composables/useProof -->
  <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useTable, useProof } from '@/composables'
import { CHANNEL_TYPE_CATALOG, PROVIDER_CATEGORY_ORDER, channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listTemplates, listPools, listPoolGroups, listPoolDialects, listTypeModels, addTemplate, updateTemplate, setTemplateStatus, delTemplate,
  type TemplateItem, type TemplateControl, type PoolDialect, type PoolView
} from '@/api/nasub'

/**
 * 渠道模板管理面板：模板路由页与站点管理的「渠道模板」弹窗共用同一份
 * （同 ChannelsPanel 的做法）。poolId 置位即弹窗场景：列表固定在该站点
 * （重置也回得来，defaultQuery 每次重建都带它）、站点过滤与站点列隐藏、
 * 新建表单的站点锁死为本站点。不置位即整页场景，行为与原页面一致。
 */
defineOptions({ name: 'NaSubTemplatesPanel' })

const props = withDefaults(defineProps<{ poolId?: number; poolName?: string }>(), {
  poolId: 0, poolName: ''
})

const { t } = useI18n()

// ── 列表（默认仅启用，服务端分页） ───────────────────────────────
const table = useTable<TemplateItem, { name?: string; poolId?: number; all?: string }>({
  api: listTemplates,
  idKey: 'id',
  // 弹窗场景把站点钉进默认过滤：resetQuery 重建时它也跟着回来
  defaultQuery: () => ({ name: undefined, poolId: props.poolId || undefined, all: 'enabled' })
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
  // 只允许选择启用的站点：启用 = 接收新渠道且无不可用原因（reason 空）
  const enabled = pools.value.filter(p => p.accept_new && !p.reason)
  // 编辑中的模板 / 弹窗固定的站点可能已停收或停用：保留展示但禁选，提示换站点
  const keep = new Set<number>()
  if (form.id > 0) keep.add(form.model.poolId)
  if (props.poolId > 0) keep.add(props.poolId)
  const heads = pools.value.filter(p => keep.has(p.id) && (p.accept_new ? !!p.reason : true))
  return [...heads, ...enabled]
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

// ── 渠道类型目录（按站点类型过滤，国外/国内大厂分组） ────────────
const typeName = (id: number) => channelTypeOf(id).name

/** 当前所选渠道类型的 schema：地址必填性与占位随类型（如 Azure 必填）。 */
const currentType = computed(() => channelTypeOf(form.model.channelType))

// ── 类型可选模型（「可选模型」页配置；未配置的类型不受限） ──────────
const typeModelsMap = ref(new Map<number, string[]>())
let typeModelsOnce: Promise<void> | null = null

/** 类型可选模型清单只取一次（后端只回已配置的类型，无行 = 自由填写）。 */
function ensureTypeModels() {
  // 失败可重试
  typeModelsOnce ??= listTypeModels()
    .then(res => {
      const map = new Map<number, string[]>()
      for (const item of res.data ?? []) {
        map.set(item.channelType, item.models.split(',').map(s => s.trim()).filter(Boolean))
      }
      typeModelsMap.value = map
    })
    .catch(() => { typeModelsOnce = null })
  return typeModelsOnce
}
onMounted(ensureTypeModels)

/** 当前渠道类型的可选模型；null = 未配置（模型字段保持自由填写）。 */
const typeOptions = computed<string[] | null>(() => typeModelsMap.value.get(form.model.channelType) ?? null)

/** 模型字段的多选值：表单口径是逗号串，多选框要数组（存量行里不在白名单
 *  的模型仍显示为选中项，移除后才能过保存校验）。 */
const modelsValue = computed<string[]>({
  get: () => form.model.models.split(',').map(s => s.trim()).filter(Boolean),
  set: v => { form.model.models = v.join(',') }
})

// ── 表单 ──────────────────────────────────────────────────────────
const saving = ref(false)
const form = reactive({ visible: false, id: 0, hasProxy: false, model: blank() })

// ── Tab 分区（new-api 格式）：打开表单一律回到基础配置 ─────────────
type TabName = 'basic' | 'routing' | 'reqres' | 'ops'
const activeTab = ref<TabName>('basic')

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
    settleRate: 1,
    // ── 路由与映射 / 请求与响应 / 测试与运维（Tab 分区字段） ──
    // 标签已下线
    autoBan: false,
    other: '',
    modelMapping: '',
    statusCodeMapping: '',
    paramOverride: '',
    headerOverride: '',
    rpmLimit: 0,
    rpmRamp: 0,
    proxyUrl: '',
    proxyClear: false
  }
}

// ── 高级选项：类型联动 ─────────────────────────────────────────────

/** other 的语义随类型换装（仿上 Key 工具的"同一输入框换标签"）：
 *  Azure=API 版本、Vertex=部署地区，其余类型不显示。 */
const isAzureType = computed(() => form.model.channelType === 3)
const isVertexType = computed(() => form.model.channelType === 41)

// 编辑器的一键示例（new-api 同款；script 常量避免模板属性转义问题）
const mmTemplates = [{ label: t('nasub.templates.jsonTemplate'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' }]
const scmTemplates = [{ label: t('nasub.templates.scmTemplate'), value: '{"429":"500","503":"500"}' }]
const regionTemplates = [{ label: t('nasub.templates.jsonTemplate'), value: '{"default":"global"}' }]
const paramTemplates = [{ label: t('nasub.templates.jsonTemplate'), value: '{"temperature":0.7,"max_tokens":4096}' }]
const hoTemplates = [{ label: t('nasub.templates.hoTemplate'), value: '{"X-Api-Key":"{api_key}"}' }]
const showOther = computed(() => isAzureType.value || isVertexType.value)
const otherLabel = computed(() => t(isAzureType.value ? 'nasub.templates.azureVersion' : 'nasub.templates.deployRegion'))
const otherPlaceholder = computed(() => t(isAzureType.value ? 'nasub.templates.azureVersionPh' : 'nasub.templates.deployRegionPh'))
const otherHint = computed(() => t(isAzureType.value ? 'nasub.templates.azureVersionHint' : 'nasub.templates.deployRegionHint'))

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
})).filter(g => g.items.length > 0))

// 站点或方言清单变化后，已选渠道类型不在允许列表里就重置，避免提交被后端拒
watch([poolDialect, allowedTypes], () => {
  const allowed = allowedTypes.value
  if (allowed && form.model.channelType > 0 && !allowed.includes(form.model.channelType)) {
    form.model.channelType = allowed[0] ?? 0
  }
})

const ready = computed(() =>
  form.model.poolId > 0 && form.model.channelType > 0 && !dialectBlocked.value &&
  form.model.name.trim() !== '' &&
  form.model.groupName !== '' &&
  // 白名单类型必须选模型（自由填写的类型仍由后端「至少一个模型」兜底）
  (typeOptions.value === null || modelsValue.value.length > 0))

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

// 换渠道类型即重置渠道配置：地址留空由用户输入（不随类型联动）、模型、
// 优先级与权重清空重来；分组随站点，不受影响。other 语义随类型换装
// （API 版本↔部署地区）。
function onTypeChange() {
  form.model.baseUrl = ''
  form.model.models = ''
  form.model.priority = 0
  form.model.weight = 0
  form.model.other = ''
}

const openCreate = async() => {
  // 站点默认选第一个启用的；列表未就绪先等它，没有可选的直接报错，不留 0 值。
  // 弹窗场景钉死为所属站点，不走"第一个启用站点"。
  await Promise.all([ensurePools(), ensureDialects(), ensureTypeModels()])
  activeTab.value = 'basic'
  if (props.poolId > 0) {
    form.id = 0
    form.hasProxy = false
    form.model = blank()
    form.model.poolId = props.poolId // watch 会取该站点的远端分组并默认第一个
    form.model.channelType = allowedTypes.value?.[0] ?? CHANNEL_TYPE_CATALOG[0]?.id ?? 0
    form.visible = true
    return
  }
  const first = pools.value.find(p => p.accept_new)
  if (!first) {
    ElMessage.error(t('nasub.templates.noPools'))
    return
  }
  form.id = 0
  form.hasProxy = false
  form.model = blank()
  form.model.poolId = first.id // watch 会取该站点的远端分组并默认第一个
  // 渠道类型默认该站点类型允许的第一个（同下拉顺序），不留 0 值；地址留空待用户输入
  form.model.channelType = allowedTypes.value?.[0] ?? CHANNEL_TYPE_CATALOG[0]?.id ?? 0
  form.visible = true
}

const openEdit = (row: TemplateItem) => {
  const x = row.extra
  form.id = row.id
  form.hasProxy = !!row.hasProxy
  activeTab.value = 'basic'
  // 高级字段从 extra 拆平；代理不回显（留空保持、勾选清除），自动禁用
  // 默认关（未设的存量模板按关展示，保存即显式写 0）。标签已下线：
  // 保存即清掉存量值。
  form.model = { ...blank(), name: row.name, channelType: row.channelType, baseUrl: row.baseUrl,
    models: row.models, groupName: row.groupName, poolId: row.poolId,
    priority: row.priority, weight: row.weight, settleRate: row.settleRate || 1,
    autoBan: x?.autoBan ?? false, other: x?.other || '',
    modelMapping: x?.modelMapping || '', statusCodeMapping: x?.statusCodeMapping || '',
    paramOverride: x?.paramOverride || '', headerOverride: x?.headerOverride || '',
    rpmLimit: x?.rpmLimit ?? 0, rpmRamp: x?.rpmRampMinutes ?? 0 }
  if (row.poolId > 0) loadGroups(row.poolId, row.groupName)
  form.visible = true
}

// ── 复制（代理是密文：不复制） ────────────────────────────────────

/** 复制：预填该模板全部可复制字段并强制走新建（名称加复制后缀，撞名由
 *  保存时的服务端唯一校验拦下，用户可先改名）。 */
const openCopy = (row: TemplateItem) => {
  const x = row.extra
  form.id = 0
  form.hasProxy = false
  activeTab.value = 'basic'
  form.model = { ...blank(), name: row.name + t('nasub.templates.copySuffix'), channelType: row.channelType,
    baseUrl: row.baseUrl, models: row.models, groupName: row.groupName, poolId: row.poolId,
    priority: row.priority, weight: row.weight, settleRate: row.settleRate || 1,
    autoBan: x?.autoBan ?? false, other: x?.other || '',
    modelMapping: x?.modelMapping || '',
    statusCodeMapping: x?.statusCodeMapping || '', paramOverride: x?.paramOverride || '',
    headerOverride: x?.headerOverride || '',
    rpmLimit: x?.rpmLimit ?? 0, rpmRamp: x?.rpmRampMinutes ?? 0 }
  if (row.poolId > 0) loadGroups(row.poolId, row.groupName)
  form.visible = true
}

// ── proof（template.save）：会话窗口内复用，连续调模板只输一次密码 ──
const { proof, withProof, proofRun } = useProof('template.save')

// ── 折扣快捷值 + 实时预览 ──────────────────────────────────────────
const rateQuickValues = [0.5, 0.8, 0.9, 1]

/** 预览的应付：面额 $1 × 折扣。后端 0 视为 1（templates.go validate），
 *  预览同口径，免得填 0 的用户看到 $0 以为打了免费折。 */
const ratePreview = computed(() => {
  const r = form.model.settleRate
  return (r && r > 0 ? r : 1).toFixed(4)
})

// ── 保存 / 状态开关 / 删除 ────────────────────────────────────────
// 标签不随表单提交（字段已下线）：后端 extra 全量替换，保存即清空存量值。
function toControl(): TemplateControl {
  const m = form.model
  return {
    name: m.name, channelType: m.channelType, baseUrl: m.baseUrl,
    models: m.models, groupName: m.groupName, poolId: m.poolId,
    priority: m.priority, weight: m.weight, settleRate: m.settleRate,
    extra: {
      other: m.other.trim(), modelMapping: m.modelMapping.trim(),
      statusCodeMapping: m.statusCodeMapping.trim(), headerOverride: m.headerOverride.trim(),
      paramOverride: m.paramOverride.trim(), autoBan: m.autoBan,
      rpmLimit: m.rpmLimit, rpmRampMinutes: m.rpmRamp
    },
    // 代理不回显：留空不带（服务端保持原值），勾了清除才显式传
    proxyUrl: m.proxyUrl.trim() || undefined,
    proxyClear: m.proxyClear || undefined
  }
}

const save = () => {
  // JSON 由双模式编辑器就地校验（不合法不会回传），直接进 proof 弹窗
  withProof(async token => {
    saving.value = true
    try {
      if (form.id) {
        await updateTemplate(form.id, toControl(), token)
      } else {
        await addTemplate(toControl(), token)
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

const toggleEnabled = (row: TemplateItem, enabled: boolean) => withProof(async token => {
  toggling.value = true
  try {
    await setTemplateStatus(row.id, enabled, token)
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

defineExpose({ refresh: () => table.getList() })
</script>

<style lang="scss" scoped>
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }

.rate-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  width: 100%;
}

.rate-preview {
  color: var(--el-text-color-primary);
  font-weight: 500;
}

// Tab 分区：表单网格里占满一行；内容区上边距收紧（表单项自带边距）
.tpl-tabs {
  width: 100%;
  margin-top: 4px;

  :deep(.el-tabs__content) { padding-top: 4px; }
  :deep(.el-tab-pane) > .el-form-item:last-child { margin-bottom: 0; }
}

.proxy-clear { margin-top: 6px; }

.rpm-baseline {
  display: flex;
  gap: 8px;

  :deep(.el-input-number) { width: 160px; }
}
</style>

<style lang="scss">
// 弹窗 append-to-body：落在组件作用域外，body 限高走全局类（类名唯一）。
// 公共字段 + 四个 Tab 的 JSON 编辑器再长也只在弹窗内滚动，footer（保存/
// 取消）恒在视口内。
.tpl-dialog .el-dialog__body {
  max-height: 66vh;
  overflow: auto;
}
</style>
