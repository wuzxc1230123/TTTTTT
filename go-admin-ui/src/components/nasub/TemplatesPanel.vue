<template>
  <el-row :gutter="16">
    <el-col :span="24" :xs="24">
      <ProTable :table="table" row-key="id" :actions-width="80">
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
        <!-- 绑定分组列：整页与弹窗都显示（多选集合，名字按绑定顺序顿号连接） -->
        <el-table-column :label="$t('nasub.templates.channelGroup')" min-width="120" show-overflow-tooltip>
          <template #default="{ row }">{{ (row.channelGroupNames || []).join('、') || '—' }}</template>
        </el-table-column>
        <el-table-column v-if="!poolId" :label="$t('nasub.templates.pool')" min-width="120">
          <template #default="{ row }">
            <!-- 绑定站点已停收/连接不可用：行仍列出（管理面看得见受影响面），
                 但模板已不可被上号选中——红标记 + 悬浮看原因 -->
            <span>{{ row.poolName || `#${row.poolId}` }}</span>
            <el-tag v-if="row.poolAcceptNew === false" type="danger" size="small" disable-transitions class="pool-state-tag">
              {{ $t('nasub.templates.poolStopped') }}
            </el-tag>
            <el-tooltip v-else-if="row.poolReason" :content="row.poolReason" placement="top">
              <el-tag type="danger" size="small" disable-transitions class="pool-state-tag">
                {{ $t('nasub.templates.poolDisabled') }}
              </el-tag>
            </el-tooltip>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.templates.group')" min-width="100">
          <template #default="{ row }">
            <el-tag
              v-for="g in String(row.groupName || '').split(',').filter(Boolean)"
              :key="g"
              type="success"
              disable-transitions
              class="remote-group-tag"
            >{{ g }}</el-tag>
            <span v-if="!String(row.groupName || '').length">—</span>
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
        </template>
      </ProTable>
    </el-col>
  </el-row>

  <!-- 表单：公共字段（名称/站点/渠道分组/渠道类型）收进基础配置 Tab，其余
       配置分四个 Tab（参考 new-api 渠道编辑页的分页格式）：基础配置 / 路由
       与映射 / 请求与响应 / 测试与运维。JSON 透传字段用双模式编辑器（可视化
       键值行 ↔ JSON 代码），保存前就地校验、非法即拦下并跳到对应 Tab。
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
    <!-- 标签列定宽 150px：auto 宽按激活分区实测，隐藏分区量出 0，切换 Tab
         即左右跳动；全表单最长标签（渠道参数覆盖 / Status code mapping）
         在两种语言下都装得下，列宽恒定。 -->
    <el-form :model="form.model" label-width="150px">
      <!-- 四个 Tab 分区常驻（new-api 格式）：公共字段（名称/站点/渠道分组/
           渠道类型）也收进基础配置，分组还没绑时用户仍能操作它们。JSON
           字段非法时保存被拦，并自动跳到对应 Tab。 -->
      <el-tabs v-model="activeTab" class="tpl-tabs">
        <!-- 基础配置：名称 / 站点 / 渠道分组（类型随分组只读）/ 远端分组 /
             地址 / 模型 / 调度 / 结算折扣 -->
        <el-tab-pane :label="$t('nasub.templates.tabBasic')" name="basic">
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
          <el-form-item :label="$t('nasub.templates.channelGroup')" required>
            <!-- 模板绑定渠道分组：可多选（同类型集合，类型随首个分组派生；下拉
                 项带类型名，选中后其余选项按该类型过滤），模型按各启用分组的
                 可用范围交集带出。编辑可增删分组，校验同新建。 -->
            <el-select
              v-model="form.model.groupIds"
              multiple
              filterable
              style="width: 100%"
              :disabled="dialectBlocked"
              :placeholder="$t('nasub.templates.channelGroupPh')"
              @change="onGroupsChange"
            >
              <el-option v-for="g in groupOptions" :key="g.id" :value="g.id" :label="g.label" :disabled="g.disabled" />
            </el-select>
            <div v-if="dialectBlocked" class="form-hint">{{ $t('nasub.templates.dialectNoTemplate') }}</div>
            <div v-else class="form-hint">{{ $t('nasub.templates.channelGroupHint') }}</div>
          </el-form-item>
          <!-- 渠道类型随绑定集合带出（只读展示）：Azure/Vertex 的 other 语义仍随它 -->
          <el-form-item v-if="form.model.channelType > 0" :label="$t('nasub.templates.supplier')">
            <el-tag type="info" disable-transitions>{{ typeName(form.model.channelType) }}</el-tag>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.group')" required>
            <!-- 远端 new-api 分组可多选：逐个须在该站点的分组列表里，落库
                 为逗号分隔随渠道推送（new-api 渠道的 group 本就支持多分组） -->
            <el-select
              v-model="remoteGroupsValue"
              multiple
              :loading="groupsLoading"
              style="width: 100%"
            >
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
            <!-- 所绑分组的可用范围非空：多选且默认整单带出（可删减，保存时
                 后端按分组范围校验）；范围空 = 不限，仍自由填写 -->
            <el-select
              v-if="groupModels.length"
              v-model="modelsValue"
              multiple
              filterable
              :reserve-keyword="false"
              style="width: 100%"
            >
              <el-option v-for="m in groupModels" :key="m" :label="m" :value="m" />
            </el-select>
            <el-input v-else v-model="form.model.models" type="textarea" :rows="2" placeholder="gpt-4o,gpt-4o-mini" />
            <div v-if="groupModels.length" class="form-hint">{{ $t('nasub.templates.modelsFromGroup') }}</div>
            <div v-else class="form-hint">{{ $t('nasub.templates.modelsRequired') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.priority')">
            <el-input-number v-model="form.model.priority" :min="0" />
            <div class="form-hint">{{ $t('nasub.templates.priorityHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.weight')">
            <el-input-number v-model="form.model.weight" :min="0" />
            <div class="form-hint">{{ $t('nasub.templates.weightHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 路由与映射：模型重定向 + 类型附加（Azure API 版本为纯文本 /
             Vertex 部署地区为 JSON 对象），全部双模式编辑器 + 一键示例 -->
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

        <!-- 请求与响应：状态码映射 / 参数覆盖 / 请求头覆盖（双模式编辑器 +
             一键示例，对齐 new-api 的可视化编辑） -->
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
          <el-form-item :label="$t('nasub.templates.rpmBaseline')">
            <div class="rpm-baseline">
              <el-input-number v-model="form.model.rpmLimit" :min="0" :max="1000000" :step="100" controls-position="right" />
              <el-input-number v-model="form.model.rpmRamp" :min="0" :max="60" controls-position="right" />
            </div>
            <div class="form-hint">{{ $t('nasub.templates.rpmBaselineHint') }}</div>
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
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import { useTable } from '@/composables'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listTemplates, listPools, listPoolGroups, listPoolDialects, listChannelGroups, addTemplate, updateTemplate, setTemplateStatus,
  type TemplateItem, type TemplateControl, type PoolDialect, type PoolView, type ChannelGroupItem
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

// ── 渠道分组（模板的绑定对象）：类型与模型口径都随分组 ─────────────
const typeName = (id: number) => channelTypeOf(id).name

/** 当前所选渠道类型的 schema：地址必填性与占位随类型（如 Azure 必填）。
 *  类型本身由所绑分组派生（channelType），这里只读它的展示属性。 */
const currentType = computed(() => channelTypeOf(form.model.channelType))

// ── 渠道分组清单（「渠道分组」页维护；绑定后模型按分组范围带出） ────
const channelGroups = ref<ChannelGroupItem[]>([])
let groupsMetaOnce: Promise<void> | null = null

/** 分组清单只取一次（无分页，分组数 ≤ 类型数）。 */
function ensureChannelGroups() {
  // 失败可重试
  groupsMetaOnce ??= listChannelGroups()
    .then(res => { channelGroups.value = res.data ?? [] })
    .catch(() => { groupsMetaOnce = null })
  return groupsMetaOnce
}
onMounted(ensureChannelGroups)

/** 当前站点类型允许且启用中的分组：表单里真正可选的集合。 */
const groupPickable = computed(() => {
  const allowed = allowedTypes.value
  return channelGroups.value.filter(g => g.enabled && (allowed === undefined || allowed.includes(g.channelType)))
})

/** 模型字段的多选值：表单口径是逗号串，多选框要数组（存量行里不在白名单
 *  的模型仍显示为选中项，移除后才能过保存校验）。 */
const modelsValue = computed<string[]>({
  get: () => form.model.models.split(',').map(s => s.trim()).filter(Boolean),
  set: v => { form.model.models = v.join(',') }
})

const splitModels = (raw?: string) => (raw || '').split(',').map(s => s.trim()).filter(Boolean)

// ── 表单 ──────────────────────────────────────────────────────────
const saving = ref(false)
const form = reactive({ visible: false, id: 0, hasProxy: false, model: blank() })

// ── Tab 分区（new-api 格式）：打开表单一律回到基础配置 ─────────────
type TabName = 'basic' | 'routing' | 'reqres' | 'ops'
const activeTab = ref<TabName>('basic')

function blank() {
  return {
    name: '',
    // 绑定的渠道分组集合（多选，同类型；类型由首个分组派生——只读口径：
    // Azure/Vertex 的 other 语义、地址必填性随它），不随表单提交的类型字段
    groupIds: [] as number[],
    channelType: 0,
    baseUrl: '',
    models: '',
    groupName: '',
    poolId: 0,
    priority: 0,
    weight: 0,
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

/** 下拉选项：同类型约束——选中集合的类型（首个分组的类型）圈定其余可选
 *  分组；已选中的分组即使停用也保留展示（禁选 + 「已停用」标记），编辑
 *  回显不落空。 */
const groupOptions = computed(() => {
  const allowed = allowedTypes.value
  const selType = selectedGroups.value[0]?.channelType
  const picked = new Set(form.model.groupIds)
  const canPick = (g: ChannelGroupItem) =>
    g.enabled && (allowed === undefined || allowed.includes(g.channelType)) &&
    (selType === undefined || g.channelType === selType)
  return channelGroups.value
    .filter(g => picked.has(g.id) || canPick(g))
    .map(g => canPick(g)
      ? { id: g.id, label: `${g.name}（${typeName(g.channelType)}）`, disabled: false }
      : { id: g.id, label: `${g.name}（${typeName(g.channelType)}）· ${t('nasub.templates.channelGroupStopped')}`, disabled: true })
})

/** 已选中的绑定分组集合（按选择顺序）。 */
const selectedGroups = computed(() =>
  form.model.groupIds
    .map(id => channelGroups.value.find(g => g.id === id))
    .filter((g): g is ChannelGroupItem => !!g))

/** 各启用绑定分组的可用模型范围交集；集合里无非空范围的启用分组 = 不限
 *  （模型字段保持自由填写）。声明落在每个启用分组范围内才能在任何绑定
 *  分组的提交里命中——与后端保存校验同口径。 */
const scopeIntersection = (ids: number[]) => {
  const scoped = ids
    .map(id => channelGroups.value.find(g => g.id === id))
    .filter((g): g is ChannelGroupItem => !!g && g.enabled && !!g.models)
    .map(g => splitModels(g.models))
  if (!scoped.length) return [] as string[]
  return scoped.reduce((acc, cur) => acc.filter(m => cur.includes(m)))
}

const groupModels = computed<string[]>(() => scopeIntersection(form.model.groupIds))

// 站点或方言清单变化后，已选集合的类型不在允许列表里就重置为第一个可选
// 分组（重置即按新集合带出模型）；集合为空留给用户先去「渠道分组」页创建。
watch([poolDialect, allowedTypes], () => {
  const allowed = allowedTypes.value
  const sel = selectedGroups.value[0]
  if (!sel) return
  if (allowed && !allowed.includes(sel.channelType)) {
    const first = groupPickable.value[0]
    if (first) applyGroups([first.id])
    else {
      form.model.groupIds = []
      form.model.channelType = 0
    }
  }
})

const ready = computed(() =>
  form.model.poolId > 0 && form.model.groupIds.length > 0 && !dialectBlocked.value &&
  form.model.name.trim() !== '' &&
  form.model.groupName !== '' &&
  // 模型必选，不允许为空：分组范围交集非空时从中勾选，交集空 = 不限时自
  // 由填写，两种形态都必须至少留一个模型（后端同样校验「至少配置一个模型」）
  modelsValue.value.length > 0)

// ── 远端分组：换站点即重取该站点 new-api 的分组列表 ────────────────
const groups = ref<string[]>([])
const groupsLoading = ref(false)

// 远端分组多选值：表单口径是逗号串（落库即这个形状），多选框要数组
const remoteGroupsValue = computed<string[]>({
  get: () => form.model.groupName.split(',').map(s => s.trim()).filter(Boolean),
  set: v => { form.model.groupName = v.join(',') }
})

async function loadGroups(poolId: number, keep: string) {
  if (poolId <= 0) { groups.value = []; return }
  groupsLoading.value = true
  try {
    const res = await listPoolGroups(poolId)
    groups.value = (res.data as unknown as string[]) ?? []
    // 编辑保留仍在该站点列表里的多选值（不在的丢弃待重选）；新建默认第一个
    const kept = keep.split(',').map(s => s.trim()).filter(s => groups.value.includes(s))
    form.model.groupName = kept.length ? kept.join(',') : (groups.value[0] ?? '')
  } finally {
    groupsLoading.value = false
  }
}

watch(() => form.model.poolId, id => { loadGroups(id, form.id ? form.model.groupName : '') })

// 绑定集合变化（多选，可增删）：类型随首个分组派生（同类型约束下集合共
// 享一个类型，与后端落库的派生快照同款）。类型变化才重置基线（地址、优
// 先级与权重清空重来，模型按新集合的交集范围带出）；同类型集合内增删不
// 清已填内容。other 语义随派生类型换装（API 版本↔部署地区）。
function applyGroups(ids: number[]) {
  form.model.groupIds = [...ids]
  const first = channelGroups.value.find(g => g.id === ids[0])
  const newType = first?.channelType ?? 0
  if (newType !== form.model.channelType) {
    form.model.channelType = newType
    form.model.baseUrl = ''
    form.model.models = scopeIntersection(ids).join(',')
    form.model.priority = 0
    form.model.weight = 0
    form.model.other = ''
  }
}

// 下拉 change（el-select multiple 以数组为参）；openEdit 的直接回填不走
// 这里，不会清掉存量行自己的模型
function onGroupsChange(ids: number[]) {
  applyGroups(ids)
}

const openCreate = async() => {
  // 站点默认选第一个启用的；列表未就绪先等它，没有可选的直接报错，不留 0 值。
  // 弹窗场景钉死为所属站点，不走"第一个启用站点"。
  await Promise.all([ensurePools(), ensureDialects(), ensureChannelGroups()])
  activeTab.value = 'basic'
  // 渠道分组默认绑第一个可选的（启用 ∩ 该站点类型允许）并按它带出模型；
  // 没有可选分组就留空，由用户先去「渠道分组」页创建（ready 拦住保存）。
  const firstGroup = groupPickable.value[0]
  if (props.poolId > 0) {
    form.id = 0
    form.hasProxy = false
    form.model = blank()
    form.model.poolId = props.poolId // watch 会取该站点的远端分组并默认第一个
    if (firstGroup) applyGroups([firstGroup.id])
    form.visible = true
    return
  }
  // 默认站点与表单下拉同一口径：启收（accept_new）且连接可用（无 reason）。
  const first = pools.value.find(p => p.accept_new && !p.reason)
  if (!first) {
    ElMessage.error(t('nasub.templates.noPools'))
    return
  }
  form.id = 0
  form.hasProxy = false
  form.model = blank()
  form.model.poolId = first.id // watch 会取该站点的远端分组并默认第一个
  if (firstGroup) applyGroups([firstGroup.id])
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
  form.model = { ...blank(), name: row.name, groupIds: [...(row.groupIds || [])], channelType: row.channelType, baseUrl: row.baseUrl,
    models: row.models, groupName: row.groupName, poolId: row.poolId,
    priority: row.priority, weight: row.weight,
    autoBan: x?.autoBan ?? false, other: x?.other || '',
    modelMapping: x?.modelMapping || '', statusCodeMapping: x?.statusCodeMapping || '',
    paramOverride: x?.paramOverride || '', headerOverride: x?.headerOverride || '',
    rpmLimit: x?.rpmLimit ?? 0, rpmRamp: x?.rpmRampMinutes ?? 0 }
  if (row.poolId > 0) loadGroups(row.poolId, row.groupName)
  form.visible = true
}

// ── 保存 / 状态开关 ───────────────────────────────────────────────
// 模板只增不删（删除接口已下线）：不要的模板停用即可，停用视同不投放。
// 标签不随表单提交（字段已下线）：后端 extra 全量替换，保存即清空存量值。
function toControl(): TemplateControl {
  const m = form.model
  return {
    name: m.name, groupIds: [...m.groupIds], baseUrl: m.baseUrl,
    models: m.models, groupName: m.groupName, poolId: m.poolId,
    priority: m.priority, weight: m.weight,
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

const save = async() => {
  // JSON 由双模式编辑器就地校验（不合法不会回传），直接保存
  saving.value = true
  try {
    if (form.id) {
      await updateTemplate(form.id, toControl())
    } else {
      await addTemplate(toControl())
    }
    ElMessage.success(form.id ? t('common.editSuccess') : t('common.addSuccess'))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
}

// 启停开关：期间禁用，失败/取消都回读不错位（同渠道页）
const toggling = ref(false)

const toggleEnabled = async(row: TemplateItem, enabled: boolean) => {
  toggling.value = true
  try {
    await setTemplateStatus(row.id, enabled)
    ElMessage.success(enabled ? t('nasub.templates.enableOk') : t('nasub.templates.disableOk'))
  } finally {
    toggling.value = false
    await table.getList()
  }
}

defineExpose({ refresh: () => table.getList() })
</script>

<style lang="scss" scoped>
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }

// Tab 分区：表单网格里占满一行；内容区上边距收紧（表单项自带边距）
.tpl-tabs {
  width: 100%;
  margin-top: 4px;

  :deep(.el-tabs__content) { padding-top: 4px; }
  :deep(.el-tab-pane) > .el-form-item:last-child { margin-bottom: 0; }
}

.proxy-clear { margin-top: 6px; }

// 远端分组多选列：相邻标签留缝
.remote-group-tag { margin-right: 4px; }

// 站点列的停收/停用标记：与站点名留缝
.pool-state-tag { margin-left: 6px; }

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
