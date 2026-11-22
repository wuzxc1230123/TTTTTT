<template>
  <div class="channels-panel">
    <!-- 消耗汇总：当前过滤集（全部页）的消耗合计，结算读这个数 -->
    <div v-if="usage" class="usage-strip">
      <span class="usage-label">{{ $t('nasub.channels.usageSummary') }}</span>
      <span class="usage-usd">${{ usage.used_dollar.toFixed(2) }}</span>
      <span class="usage-count">{{ $t('nasub.channels.usageChannels', { count: usage.count }) }}</span>
      <el-tooltip v-if="!usage.live" :content="$t('nasub.channels.usageSnapshotHint')" placement="top">
        <el-tag size="small" type="info" disable-transitions>{{ $t('nasub.channels.usageSnapshot') }}</el-tag>
      </el-tooltip>
    </div>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id" :actions-width="320">
          <template #search>
            <el-form-item :label="$t('nasub.channels.name')">
              <el-input v-model="table.query.name" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.channels.pool')">
              <el-select v-model="table.query.poolId" clearable filterable @change="onPoolFilterChange">
                <el-option
                  v-for="p in searchPoolOptions"
                  :key="p.id"
                  :value="p.id"
                  :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`"
                />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.channels.template')">
              <el-select v-model="table.query.templateId" clearable filterable>
                <el-option
                  v-for="tp in templateOptions"
                  :key="tp.id"
                  :value="tp.id"
                  :label="tp.name ? `${tp.name} (#${tp.id})` : `#${tp.id}`"
                />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.channels.status')">
              <el-select v-model="table.query.status">
                <el-option :label="$t('nasub.channels.enabled')" :value="1" />
                <el-option :label="$t('nasub.channels.disabled')" :value="2" />
                <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
              </el-select>
            </el-form-item>
            <!-- 归属：供应商下拉（与日志页一致，user_id 精确过滤；结算场景
                 最常用的"选供应商看总额"不再手打名字） -->
            <el-form-item v-if="admin" :label="$t('nasub.channels.owner')">
              <el-select v-model="table.query.ownerId" clearable filterable>
                <el-option
                  v-for="s in suppliers"
                  :key="s.userId"
                  :value="s.userId"
                  :label="s.username"
                />
              </el-select>
            </el-form-item>
          </template>

          <!-- 上号：后台与工作台都开放，按钮随权限（nasub:channels:add）显隐 -->
          <template #toolbar>
            <el-button
              v-permisaction="['nasub:channels:add']"
              type="primary"
              @click="openCreate"
            >{{ $t('nasub.channels.addTitle') }}</el-button>
          </template>

          <!-- 渠道ID：本地 id 主显（系统内沟通/筛选都用它），远端 new-api 的
               id 次行小字——在远端平台操作时才需要它 -->
          <el-table-column :label="$t('nasub.channels.channelId')" min-width="110">
            <template #default="{ row }">
              <div>{{ row.id }}</div>
              <div v-if="row.newapi_channel_id" class="remote-id">
                {{ $t('nasub.channels.remoteId') }} {{ row.newapi_channel_id }}
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.name')" prop="name" min-width="230" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.channels.pool')" min-width="110">
            <template #default="{ row }">{{ row.pool_name || (row.pool_id ? '#' + row.pool_id : '—') }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.template')" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">{{ row.template_name || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.models')" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">{{ modelSummary(row.models) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.status')" min-width="90">
            <template #default="{ row }">
              <!-- 后台可切换；工作台只读，仅显示状态 -->
              <template v-if="admin">
                <el-switch
                  :model-value="row.status === 1"
                  :disabled="toggling"
                  @change="toggleStatus(row, $event as boolean)"
                />
                <el-tooltip v-if="row.status === 3" :content="statusReason(row)" placement="top">
                  <el-tag class="status-tag" type="warning" size="small" disable-transitions>!</el-tag>
                </el-tooltip>
              </template>
              <template v-else>
                <el-tag
                  :type="row.status === 1 ? 'success' : 'info'"
                  disable-transitions
                >{{ row.status === 1 ? $t('nasub.channels.enabled') : $t('nasub.channels.disabled') }}</el-tag>
                <el-tooltip v-if="row.status === 3" :content="statusReason(row)" placement="top">
                  <el-tag class="status-tag" type="warning" size="small" disable-transitions>!</el-tag>
                </el-tooltip>
              </template>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="110">
            <template #default="{ row }">{{ Number(row.used_dollar ?? 0).toFixed(2) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.pushState')" min-width="90">
            <template #default="{ row }">
              <div class="push-stack">
                <el-tag :type="pushType(row.push_state)" disable-transitions>{{ pushLabel(row.push_state) }}</el-tag>
                <!-- 平台管控：登录凭据接入的号池，渠道禁用/删除由远端平台拒绝 -->
                <el-tooltip
                  v-if="row.platform_managed"
                  :content="$t('nasub.channels.platformManagedHint')"
                  placement="top"
                >
                  <el-tag size="small" type="warning" disable-transitions class="managed-tag">
                    {{ $t('nasub.channels.platformManaged') }}
                  </el-tag>
                </el-tooltip>
                <!-- 禁用失败：远端平台拒绝，渠道仍在运行——持久警示直至成功 -->
                <el-tooltip
                  v-if="disableFailed.includes(row.id)"
                  :content="$t('nasub.channels.disableFailedHint')"
                  placement="top"
                >
                  <el-tag size="small" type="danger" disable-transitions class="fail-tag">
                    {{ $t('nasub.channels.disableFailed') }}
                  </el-tag>
                </el-tooltip>
              </div>
            </template>
          </el-table-column>
          <el-table-column v-if="admin" :label="$t('nasub.channels.owner')" min-width="130">
            <template #default="{ row }">
              <span v-if="row.owner">{{ row.owner.username || row.owner.admin_username }}</span>
            </template>
          </el-table-column>
          <!-- 折扣（后台）：本渠道覆盖价加粗标「渠道」，否则显示随模板的基准价 -->
          <el-table-column v-if="admin" :label="$t('nasub.channels.rateCol')" min-width="110">
            <template #default="{ row }">
              <template v-if="row.settle_rate != null">
                <span class="rate-own">{{ row.settle_rate }}</span>
                <el-tag size="small" type="warning" disable-transitions class="rate-tag">
                  {{ $t('nasub.channels.rateOwn') }}
                </el-tag>
              </template>
              <span v-else class="rate-inherit">{{ row.template_rate ?? 1 }}</span>
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button v-if="row.push_state === 'failed'" link type="warning" @click="retryPush(row)">
              {{ $t('nasub.channels.retry') }}
            </el-button>
            <el-button v-if="admin" link type="primary" @click="openRate(row)">
              {{ $t('nasub.channels.rateAction') }}
            </el-button>
            <el-button link type="primary" @click="openKey(row)">{{ $t('nasub.channels.keyAction') }}</el-button>
            <el-button link type="primary" @click="openTest(row)">{{ $t('nasub.channels.test') }}</el-button>
            <el-button link type="primary" @click="openLogs(row)">{{ $t('nasub.channels.viewLogs') }}</el-button>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 上号表单：先选号池，再按类型分组选模板，然后按类型动态加载上号配置 -->
    <el-dialog v-model="form.visible" :title="$t('nasub.channels.addTitle')" width="680px" :close-on-click-modal="false">
      <el-form :model="form.model" label-width="auto">
        <el-form-item :label="$t('nasub.channels.pool')" required>
          <el-select v-model="form.model.poolId" style="width: 100%" @change="onPoolChange">
            <el-option
              v-for="p in poolOptions"
              :key="p.id"
              :value="p.id"
              :label="p.name ? `${p.name} (#${p.id})` : `#${p.id}`"
              :disabled="!p.accept_new"
            />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.template')" required>
          <el-select v-model="form.model.templateId" style="width: 100%" :disabled="!form.model.poolId" @change="onTemplateChange">
            <el-option-group v-for="g in templateGroups" :key="g.label" :label="g.label">
              <el-option
                v-for="tp in g.items"
                :key="tp.template_id"
                :label="tp.template_name"
                :value="tp.template_id"
              />

            </el-option-group>
          </el-select>
          <div v-if="form.model.poolId && poolTemplates.length === 0" class="form-hint">
            {{ $t('nasub.channels.noTemplates') }}
          </div>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.label')" required>
          <el-input v-model="form.model.label" maxlength="40" />
          <div class="form-hint">{{ $t('nasub.channels.labelHint') }}</div>
        </el-form-item>

        <!-- 动态上号配置：选了号池和模板才有；字段随渠道类型（new-api 供应商配置） -->
        <template v-if="currentTemplate">
          <el-divider content-position="left">{{ $t('nasub.channels.dynamicTitle') }}</el-divider>
          <el-form-item :label="$t('nasub.channels.type')">
            <el-tag type="info" disable-transitions>{{ typeName(currentTemplate.type) }}</el-tag>
            <el-tag v-if="currentTemplate.group" class="group-tag" type="success" disable-transitions>
              {{ currentTemplate.group }}
            </el-tag>
            <span class="form-hint group-hint">{{ $t('nasub.channels.groupFromTemplate') }}</span>
          </el-form-item>

          <!-- 渠道地址：任何一侧都不出现也不可填——地址一律随模板下发（防供应商
               把渠道指向自己的主机），要改地址去模板管理里改 -->
          <el-form-item :label="$t('nasub.channels.baseUrl')">
            <div class="form-hint">{{ $t('nasub.channels.baseUrlFromTemplate') }}</div>
          </el-form-item>

          <!-- 类型附加配置 other：Azure 版本 / 讯飞版本 / 知识库ID / CF AccountID / Vertex 区域 / Coze AgentID -->
          <el-form-item v-if="typeSpec.other" :label="t(typeSpec.other.label)" required>
            <el-input v-model="form.model.other" :placeholder="t(typeSpec.other.placeholder)" />
          </el-form-item>

          <!-- OpenAI 组织 -->
          <el-form-item v-if="typeSpec.organization" :label="t('nasub.channels.tf.openaiOrg')">
            <el-input v-model="form.model.organization" placeholder="org-..." />
          </el-form-item>

          <!-- Azure Responses API 版本（可选） -->
          <el-form-item v-if="typeSpec.azureResponses" :label="t('nasub.channels.tf.azureResponses')">
            <el-input v-model="form.model.azureResponses" placeholder="preview" />
          </el-form-item>

          <!-- Vertex AI：密钥格式二选一 + 项目 ID -->
          <template v-if="typeSpec.vertex">
            <el-form-item :label="t('nasub.channels.tf.vertexKeyType')" required>
              <el-radio-group v-model="form.model.vertexKeyType">
                <el-radio value="json">{{ t('nasub.channels.tf.vertexJson') }}</el-radio>
                <el-radio value="api_key">{{ t('nasub.channels.tf.vertexApiKey') }}</el-radio>
              </el-radio-group>
            </el-form-item>
            <el-form-item v-if="form.model.vertexKeyType === 'api_key'" :label="t('nasub.channels.tf.vertexProjectId')">
              <el-input v-model="form.model.vertexProjectId" placeholder="my-project-123" />
            </el-form-item>
          </template>

          <!-- AWS：密钥类型 + 调用方式 -->
          <template v-if="typeSpec.aws">
            <el-form-item :label="t('nasub.channels.tf.awsKeyType')" required>
              <el-radio-group v-model="form.model.awsKeyType">
                <el-radio value="ak_sk">{{ t('nasub.channels.tf.awsAkSk') }}</el-radio>
                <el-radio value="api_key">{{ t('nasub.channels.tf.awsApiKey') }}</el-radio>
              </el-radio-group>
            </el-form-item>
            <el-form-item :label="t('nasub.channels.tf.awsApiType')" required>
              <el-radio-group v-model="form.model.awsApiType">
                <el-radio value="invoke_model">invoke_model</el-radio>
                <el-radio value="mantle">mantle</el-radio>
              </el-radio-group>
            </el-form-item>
          </template>

          <!-- OpenRouter 企业账号 -->
          <el-form-item v-if="typeSpec.openrouterEnterprise" :label="t('nasub.channels.tf.enterprise')">
            <el-switch v-model="form.model.enterprise" />
          </el-form-item>

          <el-form-item :label="$t('nasub.channels.models')">
            <el-input :model-value="templateModels.join(', ')" type="textarea" :rows="2" readonly />
            <div class="form-hint">{{ $t('nasub.channels.modelsFromTemplate') }}</div>
          </el-form-item>

          <el-form-item :label="$t('nasub.channels.key')" required>
            <el-input v-if="keySingleLine" v-model="form.model.key" placeholder="sk-..." />
            <el-input
              v-else
              v-model="form.model.key"
              type="textarea"
              :rows="4"
              :placeholder="form.model.mode === 'batch' ? $t('nasub.channels.keyBatchHint') : 'sk-...'"
            />
            <div v-if="typeSpec.keyHint" class="form-hint">{{ t(typeSpec.keyHint) }}</div>
          </el-form-item>
          <el-form-item :label="$t('nasub.channels.mode')">
            <el-radio-group v-model="form.model.mode">
              <el-radio value="single">{{ $t('nasub.channels.modeSingle') }}</el-radio>
              <el-radio v-if="!singleOnly" value="batch">{{ $t('nasub.channels.modeBatch') }}</el-radio>
              <el-radio v-if="!singleOnly" value="multi_to_single">{{ $t('nasub.channels.modeMulti') }}</el-radio>
            </el-radio-group>
            <div v-if="singleOnly" class="form-hint">{{ $t('nasub.channels.singleOnlyHint') }}</div>
          </el-form-item>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="!ready" :loading="saving" @click="save">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- 结算折扣（每人每渠道各自定价）：覆盖模板价或清除回随模板 -->
    <el-dialog v-model="rate.visible" :title="$t('nasub.channels.rateTitle')" width="440px" :close-on-click-modal="false">
      <div class="form-hint rate-context">
        {{ rate.channelName }} · {{ $t('nasub.channels.rateTemplateBase') }} {{ rate.templateRate }}
      </div>
      <el-form label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.channels.rateCol')">
          <el-input-number
            v-model="rate.model"
            :min="0"
            :max="1000"
            :precision="4"
            :step="0.1"
            :placeholder="String(rate.templateRate)"
          />
          <el-button link type="warning" @click="rate.model = undefined">{{ $t('nasub.channels.rateClear') }}</el-button>
          <div class="form-hint">{{ $t('nasub.channels.rateHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="rate.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="rate.loading" @click="rateRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 修改密钥：远端全部投放同步替换；后台与工作台（归属校验在后端） -->
    <el-dialog v-model="keyDlg.visible" :title="$t('nasub.channels.keyTitle')" width="480px" :close-on-click-modal="false">
      <div class="form-hint rate-context">{{ keyDlg.channelName }}</div>
      <el-form label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.channels.keyLabel')" required>
          <el-input
            v-model="keyDlg.model"
            type="textarea"
            :rows="3"
            :placeholder="$t('nasub.channels.keyPlaceholder')"
          />
          <div class="form-hint">{{ $t('nasub.channels.keyHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="keyDlg.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="keyDlg.loading" :disabled="!keyDlg.model.trim()" @click="keyRun">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- proof 弹窗（上号/启停/折扣前） -->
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

    <!-- 渠道测试：选模型，跑 new-api 的测试并展示结果（弹窗内完成） -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />

    <!-- 查看日志：该渠道的使用日志（时间过滤，精简列） -->
    <ChannelLogsDialog v-model:visible="logs.visible" :channel="logs.channel" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import { poolOptionsOf, templateOptionsOf, templateKeptAfterPoolChange } from '@/components/nasub/channel-filter-options'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import ChannelLogsDialog from '@/components/nasub/ChannelLogsDialog.vue'
import {
  listChannels, addChannel, setChannelStatus, setChannelRate, setChannelKey, retryPlacement,
  listChannelTypes, listPoolNames, listSuppliers, issueProof,
  type ChannelItem, type ChannelTypeView, type ChannelsUsageSummary, type SupplierView
} from '@/api/nasub'

/**
 * The shared channel panel both the backend page and the workspace page
 * render (design doc §5.2). 上号（保存即同步推送并启用，渠道名 =
 * 标识-时间戳-随机4）两侧都开放，按钮只随 nasub:channels:add 权限；
 * 它与启停都是敏感操作，先过 proof（channel.save），与号池/模板页
 * 同一套交互；启停先改 new-api、成功后再落库（启停仍是后台侧操作）。
 */
const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const { t } = useI18n()

const types = ref<ChannelTypeView[]>([])
const poolNames = ref<Map<number, { name: string; accept_new: boolean }>>(new Map())
const suppliers = ref<SupplierView[]>([])

// ── The list（服务端分页，同号池页；搜索：推送名/号池/模板/状态/归属） ──
// 消耗汇总随每次列表回答回来（usage 挂在分页信封的同级字段上）。
const usage = ref<ChannelsUsageSummary | null>(null)
const table = useTable<ChannelItem, { name?: string; poolId?: number; templateId?: number; status?: number; ownerId?: number }>({
  api: async q => {
    const res = await listChannels({
      name: q.name, pool_id: q.poolId, template_id: q.templateId || undefined,
      status: q.status, user_id: q.ownerId || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    usage.value = res.data?.usage ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ name: undefined, poolId: undefined, templateId: undefined, status: 1, ownerId: undefined })
})

/** 搜索的号池下拉：全部号池（不限有无模板）；选了模板则只剩其所在号池。 */
const searchPoolOptions = computed(() =>
  poolOptionsOf([...poolNames.value.entries()].map(([id, p]) => ({ id, name: p.name })), types.value, table.query.templateId))

/** 搜索的模板下拉：启用模板去重，选了号池只显示该号池的模板
 *  （与上号表单同一步调；联动规则见 channel-filter-options）。 */
const templateOptions = computed(() =>
  templateOptionsOf(types.value, table.query.poolId))

/** 号池与模板联动：换号池后已选模板不属于它就清掉，让随后的搜索只用
 *  号池条件；清空号池不动模板（模板单独筛选仍有效）。 */
const onPoolFilterChange = () => {
  if (!templateKeptAfterPoolChange(types.value, table.query.templateId, table.query.poolId)) {
    table.query.templateId = undefined
  }
}

// 定时自动刷新（30s）：保持开关/推送/消耗新鲜；任一弹窗打开或操作进行中时跳过
const AUTO_REFRESH_MS = 30000
let autoTimer: number | undefined
const anyDialogOpen = () =>
  [form, proof, rate, test, logs].some(d => d.visible)
onMounted(() => {
  autoTimer = window.setInterval(() => {
    if (anyDialogOpen() || toggling.value) return
    void table.getList()
  }, AUTO_REFRESH_MS)
})
onBeforeUnmount(() => {
  if (autoTimer !== undefined) window.clearInterval(autoTimer)
})

onMounted(async() => {
  const asks: Promise<unknown>[] = [listChannelTypes(), listPoolNames()]
  // 归属下拉（后台侧）：一页拉足，供应商数量远超百个再分页也不迟
  if (props.admin) asks.push(listSuppliers({ pageIndex: 1, pageSize: 100 }))
  const [typesRes, poolsRes, suppliersRes] = await Promise.all(asks)
  types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
  poolNames.value = new Map(
    (((poolsRes as unknown as { data: { id: number; name: string; accept_new: boolean }[] }).data) ?? [])
      .map(p => [p.id, { name: p.name, accept_new: p.accept_new }] as const)
  )
  if (suppliersRes) {
    suppliers.value = (suppliersRes as unknown as { data: { list?: SupplierView[] }}).data?.list ?? []
  }
})

// ---- 上号：号池 → 模板（按类型分组，默认第一个，不留 0）→ 动态配置 ----
const saving = ref(false)
const form = reactive({ visible: false, model: blank() })

function blank() {
  return {
    poolId: 0, templateId: 0, label: '', key: '', mode: 'single',
    other: '', organization: '', azureResponses: '',
    vertexKeyType: 'json', vertexProjectId: '',
    awsKeyType: 'ak_sk', awsApiType: 'invoke_model',
    enterprise: false
  }
}

/** 有启用模板的号池才是可选项；停收的号池保留展示但禁选。 */
const poolOptions = computed(() => {
  const ids = [...new Set(types.value.map(tp => tp.pool_id))]
  return ids.map(id => ({
    id,
    name: poolNames.value.get(id)?.name ?? '',
    accept_new: poolNames.value.get(id)?.accept_new ?? false
  }))
})

const poolTemplates = computed(() =>
  form.model.poolId ? types.value.filter(tp => tp.pool_id === form.model.poolId) : [])

/** 模板按渠道类型分组（同 new-api 供应商选择器的分类观感）。 */
const templateGroups = computed(() => {
  const groups = new Map<number, ChannelTypeView[]>()
  for (const tp of poolTemplates.value) {
    if (!groups.has(tp.type)) groups.set(tp.type, [])
    groups.get(tp.type)!.push(tp)
  }
  return [...groups.entries()].map(([type, items]) => ({ label: typeName(type), items }))
})

const currentTemplate = computed(() =>
  types.value.find(tp => tp.template_id === form.model.templateId))

const templateModels = computed(() =>
  (currentTemplate.value?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const typeName = (id: number) => channelTypeOf(id).name

// ---- 渠道类型的差异配置（浓缩自 new-api 的供应商配置界面；地址不在其列——
// 上号表单没有地址输入，任何角色的渠道地址都由模板决定） ──────────────
interface TypeFieldSpec {
  other?: { label: string; placeholder: string } // i18n key
  organization?: boolean
  azureResponses?: boolean
  vertex?: boolean
  aws?: boolean
  openrouterEnterprise?: boolean
  keyHint?: string // i18n key
  singleOnly?: boolean
}

const TYPE_FIELDS: Record<number, TypeFieldSpec> = {
  1: { organization: true }, // OpenAI
  3: { // Azure OpenAI (the endpoint lives in the template)
    other: { label: 'nasub.channels.tf.azureVersion', placeholder: 'nasub.channels.tf.azureVersionPh' },
    azureResponses: true
  },
  18: { other: { label: 'nasub.channels.tf.sparkVersion', placeholder: 'nasub.channels.tf.sparkVersionPh' }},
  20: { openrouterEnterprise: true },
  21: { other: { label: 'nasub.channels.tf.kbId', placeholder: 'nasub.channels.tf.kbIdPh' }},
  33: { // AWS Bedrock
    aws: true,
    keyHint: 'nasub.channels.tf.awsKeyHint'
  },
  39: { other: { label: 'nasub.channels.tf.cfAccountId', placeholder: 'nasub.channels.tf.cfAccountIdPh' }},
  41: { // Vertex AI
    vertex: true,
    other: { label: 'nasub.channels.tf.vertexRegion', placeholder: 'nasub.channels.tf.vertexRegionPh' },
    singleOnly: true
  },
  49: { other: { label: 'nasub.channels.tf.cozeAgentId', placeholder: 'nasub.channels.tf.cozeAgentIdPh' }},
  57: { singleOnly: true } // Codex
}

const typeSpec = computed<TypeFieldSpec>(() =>
  TYPE_FIELDS[currentTemplate.value?.type ?? 0] ?? {})

const singleOnly = computed(() =>
  !!typeSpec.value.singleOnly ||
  (typeSpec.value.vertex && form.model.vertexKeyType === 'api_key'))

const keySingleLine = computed(() =>
  typeSpec.value.vertex && form.model.vertexKeyType === 'api_key')

const ready = computed(() => {
  const m = form.model
  if (!(m.poolId > 0 && m.templateId > 0 && m.label.trim() !== '' && m.key.trim() !== '')) {
    return false
  }
  if (typeSpec.value.other && m.other.trim() === '') return false
  return true
})

function onPoolChange() {
  // 和号池一样不留 0：默认选该号池的第一个模板
  form.model.templateId = poolTemplates.value[0]?.template_id ?? 0
  onTemplateChange()
}

function onTemplateChange() {
  // 换模板即重置类型相关的配置；模型只读随模板展示（地址无输入，随模板）
  form.model.other = ''
  form.model.mode = 'single'
}

const openCreate = () => {
  form.model = blank()
  const first = poolOptions.value.find(p => p.accept_new)
  if (first) {
    form.model.poolId = first.id
    onPoolChange()
  }
  form.visible = true
}

// ---- proof ───────────────────────────────────────────────────────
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
    const res = await issueProof({ purpose: 'channel.save', password: proof.password })
    proof.token = (res.data as unknown as { proof: string }).proof
    proof.visible = false
    proof.after?.()
  } finally {
    proof.loading = false
  }
}

// ---- 保存（异步：落库进推送队列，worker 按号池限速推送） ──────────
const save = () => withProof(async() => {
  saving.value = true
  try {
    const res = await addChannel(buildPayload(), proof.token)
    const ids = res.data as unknown as { ids: number[] }
    ElMessage.success(t('nasub.channels.addOk', { count: ids.ids.length }))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
})

// ---- 失败行的重试：回到队列再推（后端 casbin 管 portal/admin 两角色） ──
const retryPush = async(row: ChannelItem) => {
  const poolId = row.placements?.[0]?.pool_id
  if (!poolId) return
  await retryPlacement(row.id, poolId)
  ElMessage.success(t('nasub.channels.retryOk'))
  await table.getList()
}

/** extra 按类型组装：other / settings（vertex、aws、openrouter、azure）原样透传 new-api。
 *  不发 base_url：地址一律由服务端取模板值（表单没有地址输入）。 */
function buildPayload(): Record<string, unknown> {
  const m = form.model
  const payload: Record<string, unknown> = {
    template_id: m.templateId,
    label: m.label.trim(),
    key: m.key,
    mode: singleOnly.value ? 'single' : m.mode,
    models: templateModels.value.join(',')
  }
  const extra: Record<string, unknown> = {}
  if (typeSpec.value.other) extra.other = m.other.trim()
  if (typeSpec.value.organization && m.organization.trim()) extra.openai_organization = m.organization.trim()
  const settings: Record<string, unknown> = {}
  if (typeSpec.value.azureResponses && m.azureResponses.trim()) settings.azure_responses_version = m.azureResponses.trim()
  if (typeSpec.value.vertex) {
    settings.vertex_key_type = m.vertexKeyType
    if (m.vertexKeyType === 'api_key' && m.vertexProjectId.trim()) settings.vertex_project_id = m.vertexProjectId.trim()
  }
  if (typeSpec.value.aws) {
    settings.aws_key_type = m.awsKeyType
    settings.aws_api_type = m.awsApiType
  }
  if (typeSpec.value.openrouterEnterprise && m.enterprise) settings.openrouter_enterprise = true
  if (Object.keys(settings).length > 0) extra.settings = JSON.stringify(settings)
  if (Object.keys(extra).length > 0) payload.extra = extra
  return payload
}

// ---- 行内操作 ────────────────────────────────────────────────────
const toggling = ref(false)

/** 启停：先同步 new-api，成功后才落库（后端同一顺序，失败即回滚报错）。 */
// 禁用失败（远端平台管控拒绝）的持久警示：跨刷新记录，直到禁用成功或渠道消失
const LS_DISABLE_FAILED = 'nasub-disable-failed'
const disableFailed = ref<number[]>(JSON.parse(localStorage.getItem(LS_DISABLE_FAILED) || '[]'))
const rememberDisableFailed = (id: number) => {
  if (!disableFailed.value.includes(id)) disableFailed.value = [...disableFailed.value, id]
  localStorage.setItem(LS_DISABLE_FAILED, JSON.stringify(disableFailed.value))
}
const forgetDisableFailed = (id: number) => {
  disableFailed.value = disableFailed.value.filter(x => x !== id)
  localStorage.setItem(LS_DISABLE_FAILED, JSON.stringify(disableFailed.value))
}

const toggleStatus = (row: ChannelItem, enable: boolean) => withProof(async() => {
  toggling.value = true
  try {
    await setChannelStatus(row.id, enable ? 1 : 2, proof.token)
    ElMessage.success(enable ? t('nasub.channels.enableOk') : t('nasub.channels.disableOk'))
    // 禁用成功 → 该渠道的禁用失败警示解除；启用成功不涉及
    if (!enable) forgetDisableFailed(row.id)
  } catch(e) {
    // 远端平台对登录凭据账号禁用/删除渠道的拒绝 → 持久警示引导联系平台
    const msg = e instanceof Error ? e.message : String(e)
    if (/Suppliers cannot|manually disable/i.test(msg)) {
      rememberDisableFailed(row.id)
      ElMessage({ message: t('nasub.channels.platformManagedBlock'), type: 'warning', duration: 6000, showClose: true })
    } else {
      throw e
    }
  } finally {
    toggling.value = false
    await table.getList() // 失败/取消都回读，开关不留在错位状态
  }
})

// ---- 结算折扣（每人每渠道各自定价；清空 = 随模板） ─────────────────
const rate = reactive({
  visible: false, loading: false, channelId: 0, channelName: '', templateRate: 1,
  model: undefined as number | undefined
})

const openRate = (row: ChannelItem) => {
  rate.channelId = row.id
  rate.channelName = row.name || row.label
  rate.templateRate = row.template_rate ?? 1
  rate.model = row.settle_rate ?? undefined
  rate.visible = true
}

const rateRun = () => withProof(async() => {
  rate.loading = true
  try {
    await setChannelRate(rate.channelId, rate.model ?? null, proof.token)
    ElMessage.success(t('nasub.channels.rateOk'))
    rate.visible = false
    await table.getList()
  } finally {
    rate.loading = false
  }
})

// ---- 修改密钥（远端全部投放同步替换 + 本地密封更新） ─────────────
const keyDlg = reactive({
  visible: false, loading: false, channelId: 0, channelName: '', model: ''
})

const openKey = (row: ChannelItem) => {
  keyDlg.channelId = row.id
  keyDlg.channelName = row.name || row.label
  keyDlg.model = ''
  keyDlg.visible = true
}

const keyRun = () => withProof(async() => {
  keyDlg.loading = true
  try {
    await setChannelKey(keyDlg.channelId, keyDlg.model, proof.token)
    ElMessage.success(t('nasub.channels.keyOk'))
    keyDlg.visible = false
    await table.getList()
  } finally {
    keyDlg.loading = false
  }
})

// 渠道测试与查看日志：行操作只剩这两个，各自一个弹窗（设计 §5.2 的共享面板）
const test = reactive({ visible: false, channel: null as ChannelItem | null })
const logs = reactive({ visible: false, channel: null as ChannelItem | null })

const openTest = (row: ChannelItem) => {
  test.channel = row
  test.visible = true
}

const openLogs = (row: ChannelItem) => {
  logs.channel = row
  logs.visible = true
}

// ---- 视图小件 ────────────────────────────────────────────────────
const modelSummary = (models: string) => {
  const list = (models || '').split(',').filter(Boolean)
  return list.length > 3 ? list.slice(0, 3).join(', ') + ' …(+' + (list.length - 3) + ')' : models
}
const pushType = (s: string) => s === 'done' ? 'success' : s === 'failed' ? 'danger' : s === 'partial' ? 'warning' : 'info'
const pushLabel = (s: string) =>
  s === 'done' ? t('nasub.channels.pushDone') : s === 'failed' ? t('nasub.channels.pushFailed')
    : s === 'partial' ? t('nasub.channels.pushPartial') : s === 'pushing' ? t('nasub.channels.pushPushing')
      : t('nasub.channels.pushPending')
// 「!」状态警示的说明：远端回填的 status_reason 优先（登录凭据池多为
// 上架失败），没有才退回自动禁用的通用文案
const statusReason = (row: { other_info?: string }) => {
  try {
    const reason = JSON.parse(row.other_info || '{}')?.status_reason
    if (typeof reason === 'string' && reason.trim()) return reason
  } catch { /* other_info 非法 JSON 时走通用文案 */ }
  return t('nasub.channels.autoDisabled')
}
</script>

<style lang="scss" scoped>
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
.group-tag { margin-left: 8px; }
.group-hint { margin-left: 8px; }
.status-tag { margin-left: 4px; }

// 渠道ID列的远端 id 次行：弱化小字
.remote-id { color: var(--el-text-color-secondary); font-size: 12px; }

.push-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
}

.managed-tag { cursor: help; }

// 折扣列：覆盖价醒目、继承价弱化
.rate-own { font-weight: 600; color: var(--el-color-warning); }

.rate-tag { margin-left: 4px; }

.rate-inherit { color: var(--el-text-color-secondary); }

.rate-context { margin-bottom: 12px; }

// 消耗汇总条：数字大写醒目，渠道数与快照口径提示弱化。
.usage-strip {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 16px;
  margin-bottom: 12px;
  background: var(--el-fill-color-light);
  border-radius: 4px;
}

.usage-label { color: var(--el-text-color-secondary); font-size: 13px; }

.usage-usd {
  font-size: 18px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--el-color-primary);
}

.usage-count { color: var(--el-text-color-secondary); font-size: 12px; }
</style>
