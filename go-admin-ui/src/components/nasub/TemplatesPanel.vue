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
          <!-- 上游域名特批（方案决策点 D5）：官方域之外的地址逐 host 放行，事由留痕 -->
          <el-button @click="grantsVisible = true">{{ $t('nasub.upstreamGrants.title') }}</el-button>
        </template>

        <el-table-column :label="$t('nasub.templates.name')" prop="name" min-width="140" show-overflow-tooltip />
        <el-table-column :label="$t('nasub.templates.type')" min-width="120">
          <template #default="{ row }">
            <el-tag type="info" disable-transitions>{{ typeName(row.channelType) }}</el-tag>
          </template>
        </el-table-column>
        <!-- 绑定分组列：整页与弹窗都显示（单选绑定；存量多绑行按顺序顿号连接） -->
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
    class="ga-dlg"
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
            <!-- 模板绑定渠道分组：单选（类型随分组派生；下拉项带类型名），模型
                 按分组可用范围带出。编辑态只读：绑定分组创建后锁定，要换分组
                 就新建模板（存量多绑行原样保留、不在这里被动）。 -->
            <el-select
              v-model="groupIdValue"
              filterable
              style="width: 100%"
              :disabled="dialectBlocked || !!form.id"
              :placeholder="$t('nasub.templates.channelGroupPh')"
            >
              <el-option v-for="g in groupOptions" :key="g.id" :value="g.id" :label="g.label" :disabled="g.disabled" />
            </el-select>
            <div v-if="dialectBlocked" class="form-hint">{{ $t('nasub.templates.dialectNoTemplate') }}</div>
            <div v-else-if="form.id" class="form-hint">{{ $t('nasub.templates.channelGroupLocked') }}</div>
            <div v-else class="form-hint">{{ $t('nasub.templates.channelGroupHint') }}</div>
          </el-form-item>
          <!-- 渠道类型随绑定分组带出（只读展示）：地址必填性随它；
               Azure 的版本随上号密钥，模板里已无 other -->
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

        <!-- 路由与映射：模型重定向（双模式编辑器）。类型附加已下线：
             Azure 的 API 版本随上号密钥，Vertex 部署地区不再由模板配置 -->
        <el-tab-pane :label="$t('nasub.templates.tabRouting')" name="routing">
          <el-form-item :label="$t('nasub.templates.modelMapping')">
            <!-- 键候选 = 模板的模型清单：可视化行是组合框，并可按规则批量生成映射 -->
            <CodeJsonEditor
              v-model="form.model.modelMapping"
              field="modelMapping"
              mapping
              :name="$t('nasub.templates.modelMapping')"
              :example="JSON_EXAMPLES.mapping"
              :key-options="modelsValue"
              :rows="4"
              :templates="mmTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.modelMappingHint') }}</div>
          </el-form-item>
        </el-tab-pane>

        <!-- 请求与响应：状态码映射 / 参数覆盖 / 请求头覆盖（双模式编辑器 +
             一键示例，对齐 new-api 的可视化编辑） -->
        <el-tab-pane :label="$t('nasub.templates.tabReqRes')" name="reqres">
          <el-form-item :label="$t('nasub.templates.statusCodeMapping')">
            <CodeJsonEditor
              v-model="form.model.statusCodeMapping"
              field="statusCodeMapping"
              :name="$t('nasub.templates.statusCodeMapping')"
              :example="JSON_EXAMPLES.status"
              :key-label="$t('nasub.templates.scmKey')"
              :value-label="$t('nasub.templates.scmValue')"
              :key-placeholder="$t('nasub.templates.scmKeyPh')"
              :rows="4"
              :templates="scmTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.statusCodeMappingHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.paramOverride')">
            <CodeJsonEditor
              v-model="form.model.paramOverride"
              field="paramOverride"
              :name="$t('nasub.templates.paramOverride')"
              :example="JSON_EXAMPLES.param"
              :key-label="$t('nasub.templates.paramKey')"
              :value-label="$t('nasub.templates.paramValue')"
              :rows="4"
              :templates="paramTemplates"
            />
            <div class="form-hint">{{ $t('nasub.templates.paramOverrideHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.templates.headerOverride')">
            <CodeJsonEditor
              v-model="form.model.headerOverride"
              field="headerOverride"
              :name="$t('nasub.templates.headerOverride')"
              :example="JSON_EXAMPLES.header"
              :key-label="$t('nasub.templates.hoKey')"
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
      <el-button type="primary" :loading="saving" :disabled="!ready" @click="save">{{ $t('nasub.templates.saveTpl') }}</el-button>
    </template>
  </el-dialog>

  <!-- 停用确认：名下还在跑的渠道 + 可选的级联停用（不勾 = 只挡新上号） -->
  <DisableConfirmDialog v-model:visible="disabling" :targets="disableTargets" @done="table.getList()" />

  <!-- 上游域名特批（方案决策点 D5）：官方域之外逐 host 放行，事由留痕 -->
  <UpstreamGrantsDialog v-model="grantsVisible" />
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import DisableConfirmDialog from '@/components/nasub/DisableConfirmDialog.vue'
import UpstreamGrantsDialog from '@/components/nasub/UpstreamGrantsDialog.vue'
import { useTable } from '@/composables'
import { guardJsonFields, type JsonFieldRef } from '@/composables/jsonFieldGuard'
import { MAPPING_EXAMPLE } from '@/constants/jsonField'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  listTemplates, listPools, listPoolGroups, listPoolDialects, listChannelGroups, addTemplate, updateTemplate, setTemplateStatus,
  type TemplateItem, type TemplateControl, type PoolDialect, type PoolView, type ChannelGroupItem, type DisableTarget
} from '@/api/nasub'

/**
 * 渠道模板管理面板：模板路由页与站点管理的「渠道模板」弹窗共用同一份
 * （同 ChannelsPanel 的做法）。poolId 置位即弹窗场景：列表固定在该站点
 * （重置也回得来，defaultQuery 每次重建都带它）、站点过滤与站点列隐藏、
 * 新建表单的站点锁死为本站点。不置位即整页场景，行为与原页面一致。
 */
defineOptions({ name: 'NaSubTemplatesPanel' })

// 特批弹窗的开关（工具栏入口）：模板页即后台页面，供应商本就不在此。
const grantsVisible = ref(false)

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
    // 绑定的渠道分组（表单单选，落库仍是数组口径；类型由它派生——只读口径：
    // 地址必填性随它；Azure 的版本随上号密钥），不随表单提交的类型字段
    groupIds: [] as number[],
    channelType: 0,
    baseUrl: '',
    models: '',
    groupName: '',
    poolId: 0,
    priority: 0,
    weight: 0,
    // ── 路由与映射 / 请求与响应 / 测试与运维（Tab 分区字段） ──
    // 标签与 Vertex 部署地区（other）已下线
    autoBan: false,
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

// ── 编辑器的一键示例（new-api 同款；script 常量避免模板属性转义问题） ──
const mmTemplates = [{ label: t('nasub.templates.jsonTemplate'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' }]
const scmTemplates = [{ label: t('nasub.templates.scmTemplate'), value: '{"429":"500","503":"500"}' }]
const paramTemplates = [{ label: t('nasub.templates.jsonTemplate'), value: '{"temperature":0.7,"max_tokens":4096}' }]
const hoTemplates = [{ label: t('nasub.templates.hoTemplate'), value: '{"X-Api-Key":"{api_key}"}' }]
/** 校验提示里展示的「应该长什么样」：每个字段一句，照着改就能过。 */
const JSON_EXAMPLES = {
  mapping: MAPPING_EXAMPLE,
  status: '{"429":"500"}',
  param: '{"temperature":0.7}',
  header: '{"X-Api-Key":"{api_key}"}'
} as const

/** 当前站点的方言（方言列存在之前的存量站点说 newapi）。 */
const poolDialect = computed(() =>
  pools.value.find(p => p.id === form.model.poolId)?.dialect || 'newapi')

const dialectPolicy = computed(() => dialects.value.find(d => d.id === poolDialect.value))

/** 已退役/未知站点类型（清单已加载但无策略）：不可建模板。 */
const dialectBlocked = computed(() => dialects.value.length > 0 && !dialectPolicy.value)

/** 该站点类型允许的渠道类型；未加载完成前不过滤。 */
const allowedTypes = computed(() => dialectPolicy.value?.channel_types)

/** 渠道分组的单选值：表单口径仍是 groupIds 数组（落库形状不变），单选框
 *  只取首元素；换绑即 applyGroups（类型、模型随行）。编辑态下拉只读，存
 *  量多绑定行原样保留、不会被这里动到。 */
const groupIdValue = computed<number | undefined>({
  get: () => form.model.groupIds[0],
  set: v => { if (typeof v === 'number' && v > 0) applyGroups([v]) }
})

/** 下拉选项：启用 ∩ 站点类型允许；当前绑定的分组即使停用也保留展示（禁
 *  选 + 「已停用」标记），编辑回显不落空。 */
const groupOptions = computed(() => {
  const allowed = allowedTypes.value
  const picked = new Set(form.model.groupIds)
  const canPick = (g: ChannelGroupItem) =>
    g.enabled && (allowed === undefined || allowed.includes(g.channelType))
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

/** 绑定分组的可用模型范围；分组未配范围（或不存在/停用）= 不限（模型字
 *  段保持自由填写）。口径与后端保存校验一致（范围非空时须落在其中）。 */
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

// 绑定分组变化（单选换绑）：类型随分组派生（与后端落库的派生快照同款）。
// 类型变化才重置基线（地址、优先级与权重清空重来）；模型一律按新分组的
// 可用范围整单带出（换绑即跟随，可删减）。openEdit 的直接回填不走这里，
// 不会清存量行的模型。
function applyGroups(ids: number[]) {
  const id = ids[0] ?? 0
  form.model.groupIds = id > 0 ? [id] : []
  const first = channelGroups.value.find(g => g.id === id)
  const newType = first?.channelType ?? 0
  if (newType !== form.model.channelType) {
    form.model.channelType = newType
    form.model.baseUrl = ''
    form.model.priority = 0
    form.model.weight = 0
  }
  form.model.models = scopeIntersection(form.model.groupIds).join(',')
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
    autoBan: x?.autoBan ?? false,
    modelMapping: x?.modelMapping || '', statusCodeMapping: x?.statusCodeMapping || '',
    paramOverride: x?.paramOverride || '', headerOverride: x?.headerOverride || '',
    rpmLimit: x?.rpmLimit ?? 0, rpmRamp: x?.rpmRampMinutes ?? 0 }
  if (row.poolId > 0) loadGroups(row.poolId, row.groupName)
  form.visible = true
}

// ── 保存 / 状态开关 ───────────────────────────────────────────────
// 模板只增不删（删除接口已下线）：不要的模板停用即可，停用视同不投放。
// 标签与 Vertex 部署地区（other）不随表单提交（字段已下线）：后端 extra
// 全量替换，保存即清空存量值（上号侧区域基线落到内置默认，供货自填的
// 区域不受影响）。
function toControl(): TemplateControl {
  const m = form.model
  return {
    name: m.name, groupIds: [...m.groupIds], baseUrl: m.baseUrl,
    models: m.models, groupName: m.groupName, poolId: m.poolId,
    priority: m.priority, weight: m.weight,
    extra: {
      modelMapping: m.modelMapping.trim(),
      statusCodeMapping: m.statusCodeMapping.trim(), headerOverride: m.headerOverride.trim(),
      paramOverride: m.paramOverride.trim(), autoBan: m.autoBan,
      rpmLimit: m.rpmLimit, rpmRampMinutes: m.rpmRamp
    },
    // 代理不回显：留空不带（服务端保持原值），勾了清除才显式传
    proxyUrl: m.proxyUrl.trim() || undefined,
    proxyClear: m.proxyClear || undefined
  }
}

/** 本次表单里出现的 JSON 字段，各带「怎么把它露出来」——拦下后先切到它
 *  所在的 Tab，闸门再把页面滚到编辑器上。 */
function jsonFields(): JsonFieldRef[] {
  const m = form.model
  const routing = () => { activeTab.value = 'routing' }
  const reqres = () => { activeTab.value = 'reqres' }
  return [
    { field: 'modelMapping', value: m.modelMapping, name: t('nasub.templates.modelMapping'),
      example: JSON_EXAMPLES.mapping, mapping: true, reveal: routing },
    { field: 'statusCodeMapping', value: m.statusCodeMapping, name: t('nasub.templates.statusCodeMapping'),
      example: JSON_EXAMPLES.status, reveal: reqres },
    { field: 'paramOverride', value: m.paramOverride, name: t('nasub.templates.paramOverride'),
      example: JSON_EXAMPLES.param, reveal: reqres },
    { field: 'headerOverride', value: m.headerOverride, name: t('nasub.templates.headerOverride'),
      example: JSON_EXAMPLES.header, reveal: reqres }
  ]
}

const save = async() => {
  // JSON 字段的闸门：编辑器是所见即所存的，写坏的文本就留在表单里——保存
  // 这一步逐个校验，有一处不合法就拦下并带到它面前，不拿坏值去请求
  if (!await guardJsonFields(jsonFields())) return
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
// 停用确认弹窗（见 DisableConfirmDialog）：开关关掉时先出它，不直接调接口
const disabling = ref(false)
const disableTargets = ref<DisableTarget[]>([])

const toggleEnabled = async(row: TemplateItem, enabled: boolean) => {
  if (!enabled) {
    disableTargets.value = [{ kind: 'template', id: row.id, name: row.name }]
    disabling.value = true
    return
  }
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
