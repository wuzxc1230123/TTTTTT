<template>
  <div class="channels-panel">
    <!-- 消耗汇总：当前过滤集（全部页）的消耗合计，结算读这个数 -->
    <div v-if="usage" class="usage-strip">
      <span class="usage-label">{{ $t('nasub.channels.usageSummary') }}</span>
      <span class="usage-usd">${{ usage.used_dollar.toFixed(2) }}</span>
      <span class="usage-count">{{ $t('nasub.channels.usageChannels', { count: usage.count }) }}</span>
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
            <!-- 归属：供应商下拉（user_id 精确过滤；结算场景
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
                <!-- 平台管控：登录凭据接入的站点，渠道禁用/删除由远端平台拒绝 -->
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
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 上号表单：先选站点，再按类型分组选模板，然后按类型动态加载上号配置 -->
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

        <!-- 动态上号配置：选了站点和模板才有；字段随渠道类型（new-api 供应商配置） -->
        <template v-if="currentTemplate">
          <el-divider content-position="left">{{ $t('nasub.channels.dynamicTitle') }}</el-divider>
          <el-form-item :label="$t('nasub.channels.type')">
            <el-tag type="info" disable-transitions>{{ typeName(currentTemplate.type) }}</el-tag>
            <el-tag v-if="currentTemplate.group" class="group-tag" type="success" disable-transitions>
              {{ currentTemplate.group }}
            </el-tag>
            <span class="form-hint group-hint">{{ $t('nasub.channels.groupFromTemplate') }}</span>
          </el-form-item>

          <!-- 渠道地址：随模板下发的类型只显示提示（防供应商把渠道指向自己
               的主机，要改地址去模板管理里改）；Azure 这类 endpoint 逐资源
               不同的类型走 ProviderFields 的 base_url 字段，随密钥填 -->
          <el-form-item v-if="!hasChannelBaseUrl" :label="$t('nasub.channels.baseUrl')">
            <div class="form-hint">{{ $t('nasub.channels.baseUrlFromTemplate') }}</div>
          </el-form-item>

          <!-- 类型附加配置：schema 驱动，渲染随密钥走的字段（other/settings/organization） -->
          <ProviderFields :fields="channelFields" :model="form.model" @set="onFieldSet" />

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
            <!-- Vertex JSON 凭据：与 new-api 对齐的虚线上传区，点击选文件 -->
            <div
              v-if="currentType.keyUploadAccept && form.model.vertexKeyType !== 'api_key'"
              class="key-upload-zone"
              @click="keyFileInput?.click()"
            >
              <el-icon><UploadFilled /></el-icon>
              <span>{{ $t('nasub.channels.tf.keyUploadBtn') }}</span>
            </div>
            <input
              ref="keyFileInput"
              type="file"
              :accept="currentType.keyUploadAccept"
              multiple
              hidden
              @change="onKeyFiles"
            >
            <div v-if="currentType.keyHintKey" class="form-hint">{{ t(currentType.keyHintKey) }}</div>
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

    <!-- 修改渠道：与上号表单同款布局——站点/模板/标识/类型/模型只读，
         密钥与上号时填的类型附加配置可改；留空的密钥保持现有凭据。
         远端全部投放同步替换；后台与工作台（归属校验在后端） -->
    <el-dialog v-model="keyDlg.visible" :title="$t('nasub.channels.keyTitle')" width="680px" :close-on-click-modal="false">
      <div class="form-hint rate-context">{{ keyDlg.channelName }}</div>
      <el-form label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.channels.pool')">
          <el-input :model-value="keyDlg.poolName" disabled />
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.template')">
          <el-input :model-value="keyDlg.templateName" disabled />
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.label')">
          <el-input :model-value="keyDlg.labelText" disabled />
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.type')">
          <el-tag type="info" disable-transitions>{{ typeName(keyDlg.type) }}</el-tag>
          <el-tag class="group-tag" type="success" disable-transitions>{{ keyDlg.group }}</el-tag>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.models')">
          <el-input :model-value="keyDlg.models" type="textarea" :rows="2" readonly />
          <div class="form-hint">{{ $t('nasub.channels.modelsFromTemplate') }}</div>
        </el-form-item>

        <template v-if="editFields.length > 0">
          <el-divider content-position="left">{{ $t('nasub.channels.dynamicTitle') }}</el-divider>
          <ProviderFields :fields="editFields" :model="keyDlg.model" @set="onEditFieldSet" />
        </template>

        <el-form-item :label="$t('nasub.channels.key')">
          <el-input
            v-model="keyDlg.model.key"
            type="textarea"
            :rows="3"
            :placeholder="$t('nasub.channels.keyPlaceholder')"
          />
          <div class="form-hint">{{ $t('nasub.channels.keyHint') }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="keyDlg.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="keyDlg.loading" @click="keyRun">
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

  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { UploadFilled } from '@element-plus/icons-vue'

import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  blankProviderModel, buildExtra, channelTypeOf, providerFieldsReady, type ProviderField
} from '@/constants/nasubChannelTypes'
import { poolOptionsOf, templateOptionsOf, templateKeptAfterPoolChange } from '@/components/nasub/channel-filter-options'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import ProviderFields from '@/components/nasub/ProviderFields.vue'
import {
  listChannels, addChannel, setChannelStatus, setChannelRate, setChannelKey, retryPlacement,
  listChannelTypes, listPoolNames, listSuppliers, issueProof,
  type ChannelItem, type ChannelTypeView, type ChannelsUsageSummary, type SupplierView
} from '@/api/nasub'

/**
 * The shared channel panel both the backend page and the workspace page
 * render (design doc §5.2). 上号（保存即同步推送并启用，渠道名 =
 * 标识-时间戳-随机4）两侧都开放，按钮只随 nasub:channels:add 权限；
 * 它与启停都是敏感操作，先过 proof（channel.save），与站点/模板页
 * 同一套交互；启停先改 new-api、成功后再落库（启停仍是后台侧操作）。
 */
const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const { t } = useI18n()

const types = ref<ChannelTypeView[]>([])
const poolNames = ref<Map<number, { name: string; accept_new: boolean }>>(new Map())
const suppliers = ref<SupplierView[]>([])

// ── The list（服务端分页，同站点页；搜索：推送名/站点/模板/状态/归属） ──
// 消耗汇总随每次列表回答回来（usage 挂在分页信封的同级字段上）。
const usage = ref<ChannelsUsageSummary | null>(null)
let usageReqSeq = 0
const table = useTable<ChannelItem, { name?: string; poolId?: number; templateId?: number; status?: number; ownerId?: number }>({
  api: async q => {
    // 竞态防护：只有最后一次请求能写 usage（搜索与 30s 自动刷新交叠时，
    // 过期响应的汇总会压在新过滤集的表上——那数字是结算口径）。
    const seq = ++usageReqSeq
    const res = await listChannels({
      name: q.name, pool_id: q.poolId, template_id: q.templateId || undefined,
      status: q.status, user_id: q.ownerId || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    if (seq === usageReqSeq) usage.value = res.data?.usage ?? null
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ name: undefined, poolId: undefined, templateId: undefined, status: 1, ownerId: undefined })
})

/** 搜索的站点下拉：全部站点（不限有无模板）；选了模板则只剩其所在站点。 */
const searchPoolOptions = computed(() =>
  poolOptionsOf([...poolNames.value.entries()].map(([id, p]) => ({ id, name: p.name })), types.value, table.query.templateId))

/** 搜索的模板下拉：启用模板去重，选了站点只显示该站点的模板
 *  （与上号表单同一步调；联动规则见 channel-filter-options）。 */
const templateOptions = computed(() =>
  templateOptionsOf(types.value, table.query.poolId))

/** 站点与模板联动：换站点后已选模板不属于它就清掉，让随后的搜索只用
 *  站点条件；清空站点不动模板（模板单独筛选仍有效）。 */
const onPoolFilterChange = () => {
  if (!templateKeptAfterPoolChange(types.value, table.query.templateId, table.query.poolId)) {
    table.query.templateId = undefined
  }
}

// 定时自动刷新（30s）：保持开关/推送/消耗新鲜；任一弹窗打开或操作进行中时跳过
const AUTO_REFRESH_MS = 30000
let autoTimer: number | undefined
const anyDialogOpen = () =>
  [form, proof, rate, test, keyDlg].some(d => d.visible)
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

// ---- 上号：站点 → 模板（按类型分组，默认第一个，不留 0）→ 动态配置 ----
const saving = ref(false)
const form = reactive({ visible: false, model: blank() })

/** 固定键之外是随供应商类型变化的动态键（索引签名），由 schema 初始化/重置。 */
interface ChannelFormModel {
  poolId: number
  templateId: number
  label: string
  key: string
  mode: string
  [dynamicKey: string]: unknown
}

function blank(): ChannelFormModel {
  return { poolId: 0, templateId: 0, label: '', key: '', mode: 'single' }
}

/** 有启用模板的站点才是可选项；停收的站点保留展示但禁选。 */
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

// ---- 渠道类型的差异配置：schema 驱动（CHANNEL_TYPE_CATALOG 的注册表），
// 地址不在其列——上号表单没有地址输入，任何角色的渠道地址都由模板决定 ──
const currentType = computed(() => channelTypeOf(currentTemplate.value?.type ?? 0))

const channelFields = computed<ProviderField[]>(() => currentType.value.fields)
/** 该类型的地址是否随密钥走（Azure 的 base_url 字段）：是则不再显示
 *  「地址随模板」的静态提示，地址输入由 ProviderFields 渲染。 */
const hasChannelBaseUrl = computed(() => channelFields.value.some(f => f.target === 'base_url'))

const condMet = (c?: { key: string; equals: string }) =>
  !!c && form.model[c.key] === c.equals

const singleOnly = computed(() => condMet(currentType.value.singleOnlyWhen))

const keySingleLine = computed(() => condMet(currentType.value.keySingleLineWhen))

const onFieldSet = (key: string, value: unknown) => {
  form.model[key] = value
}

const ready = computed(() =>
  form.model.poolId > 0 && form.model.templateId > 0 &&
  form.model.label.trim() !== '' && form.model.key.trim() !== '' &&
  providerFieldsReady(channelFields.value, form.model))

function onPoolChange() {
  // 和站点一样不留 0：默认选该站点的第一个模板
  form.model.templateId = poolTemplates.value[0]?.template_id ?? 0
  onTemplateChange()
}

function onTemplateChange() {
  // 换模板即按新类型的 schema 重置动态配置（固定键不动）；模型只读随模板
  // 展示（地址无输入，随模板）
  Object.assign(form.model, blankProviderModel(channelFields.value))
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

// ---- Vertex 服务账号 JSON：文件上传（与 new-api 表单对齐） ────────
// 单模式取第一个文件；批量模式每文件一行，追加到已有内容之后。
const keyFileInput = ref<HTMLInputElement>()
const onKeyFiles = (e: Event) => {
  const input = e.target as HTMLInputElement
  const files = [...(input.files ?? [])]
  input.value = ''
  if (files.length === 0) return
  void Promise.all(files.map(f => f.text())).then(texts => {
    const cleaned = texts.map(t => t.trim()).filter(Boolean)
    if (cleaned.length === 0) return
    if (form.model.mode === 'single' || singleOnly.value) {
      form.model.key = cleaned[0]
    } else {
      const lines = form.model.key.trim() ? form.model.key.split(/\r?\n/).filter(Boolean) : []
      form.model.key = [...lines, ...cleaned].join('\n')
    }
    ElMessage.success(t('nasub.channels.tf.keyUploadOk', { n: cleaned.length }))
  })
}

/** Vertex JSON 凭据必须是合法 JSON（new-api 同款校验）：返回第一段非法
 *  文本的序号（1 起），全部合法返回 0。api_key 模式与本类型无关时跳过。 */
const badVertexJsonAt = (): number => {
  if (currentType.value.id !== 41 || form.model.vertexKeyType === 'api_key') return 0
  const parts = (singleOnly.value || form.model.mode === 'single')
    ? [form.model.key]
    : form.model.key.split(/\r?\n/)
  let i = 0
  for (const p of parts) {
    const s = p.trim()
    if (!s) continue
    i++
    try {
      JSON.parse(s)
    } catch {
      return i
    }
  }
  return 0
}

// ---- 保存（异步：落库进推送队列，worker 按站点限速推送） ──────────
// 供应商（工作台，admin=false）免 proof：后端对供应商豁免同一密码的二次
// 验证；若后端仍要 proof（管理员误入工作台页），回退弹一次验证框重试。
const runSave = async() => {
  saving.value = true
  try {
    const res = await addChannel(buildPayload(), proof.token)
    const ids = res.data as unknown as { ids: number[] }
    ElMessage.success(t('nasub.channels.addOk', { count: ids.ids.length }))
    form.visible = false
    await table.getList()
  } catch (e) {
    if (!props.admin && String((e as Error)?.message || '').includes('需要先验证身份')) {
      withProof(() => void runSave())
      return
    }
    throw e
  } finally {
    saving.value = false
  }
}

const save = () => {
  const bad = badVertexJsonAt()
  if (bad > 0) {
    ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: bad }))
    return
  }
  if (props.admin) {
    withProof(() => void runSave())
  } else {
    void runSave()
  }
}

// ---- 失败行的重试：回到队列再推（后端 casbin 管 portal/admin 两角色） ──
const retryPush = async(row: ChannelItem) => {
  const poolId = row.placements?.[0]?.pool_id
  if (!poolId) return
  await retryPlacement(row.id, poolId)
  ElMessage.success(t('nasub.channels.retryOk'))
  await table.getList()
}

/** extra 按 schema 组装（other / settings / openai_organization 原样透传
 *  new-api，空值不送）。不发 base_url：地址一律由服务端取模板值（表单
 *  没有地址输入）。 */
function buildPayload(): Record<string, unknown> {
  const m = form.model
  const payload: Record<string, unknown> = {
    template_id: m.templateId,
    label: m.label.trim(),
    key: m.key,
    mode: singleOnly.value ? 'single' : m.mode,
    models: templateModels.value.join(',')
  }
  const extra = buildExtra(channelFields.value, m)
  if (extra) payload.extra = extra
  return payload
}

// ---- 行内操作 ────────────────────────────────────────────────────
const toggling = ref(false)

/** 启停：先同步 new-api，成功后才落库（后端同一顺序，失败即回滚报错）。 */
// 禁用失败（远端平台管控拒绝）的持久警示：跨刷新记录，直到禁用成功或渠道消失
const LS_DISABLE_FAILED = 'nasub-disable-failed'
const loadDisableFailed = (): number[] => {
  try {
    const v = JSON.parse(localStorage.getItem(LS_DISABLE_FAILED) || '[]')
    return Array.isArray(v) ? v : []
  } catch {
    return [] // 键值损坏不应挂掉整个面板
  }
}
const disableFailed = ref<number[]>(loadDisableFailed())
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
  visible: false, loading: false, channelId: 0, channelName: '',
  poolName: '', templateName: '', labelText: '', group: '', models: '',
  type: 0,
  model: {} as Record<string, unknown>
})

/** 修改弹窗的类型附加字段：与上号同一份 schema（按渠道类型）。 */
const editFields = computed<ProviderField[]>(() => channelTypeOf(keyDlg.type).fields)

/** 行数据 → 修改弹窗的初始值：密钥空（留空 = 保持），附加配置按远端现值回填。 */
const editPrefill = (row: ChannelItem): Record<string, unknown> => {
  const model: Record<string, unknown> = { key: '' }
  // 回填源优先 spec 冻结的 edit_extra（完整），远端行字段兜底（旧渠道）
  const src = row.edit_extra ?? {}
  let settings: Record<string, unknown> = {}
  try {
    const rawSettings = src.settings ?? row.settings
    settings = rawSettings ? JSON.parse(rawSettings) as Record<string, unknown> : {}
  } catch { /* settings 非法时按空处理，字段以空起步 */ }
  for (const f of channelTypeOf(row.type).fields) {
    if (f.target === 'other') model[f.key] = src.other ?? row.other ?? ''
    else if (f.target === 'organization') model[f.key] = src.openai_organization ?? row.openai_organization ?? ''
    else if (f.target === 'base_url') model[f.key] = src.base_url ?? row.base_url ?? ''
    else if (f.settingKey) model[f.key] = settings[f.settingKey] ?? ''
  }
  return model
}

const onEditFieldSet = (key: string, value: unknown) => {
  keyDlg.model[key] = value
}

const openKey = (row: ChannelItem) => {
  keyDlg.channelId = row.id
  keyDlg.channelName = row.name || row.label
  keyDlg.poolName = row.pool_name || `#${row.pool_id}`
  keyDlg.templateName = row.template_name || `#${row.template_id ?? ''}`
  keyDlg.labelText = row.label
  keyDlg.group = row.group
  keyDlg.models = row.models
  keyDlg.type = row.type
  keyDlg.model = editPrefill(row)
  keyDlg.visible = true
}

// 修改（密钥与上号附加配置）：供应商免 proof（与上号同一豁免），后端仍要时回退弹验证框
const runKey = async() => {
  keyDlg.loading = true
  try {
    const extra = buildExtra(editFields.value, keyDlg.model)
    await setChannelKey(keyDlg.channelId, String(keyDlg.model.key ?? ''), extra, proof.token)
    ElMessage.success(t('nasub.channels.keyOk'))
    keyDlg.visible = false
    await table.getList()
  } catch (e) {
    if (!props.admin && String((e as Error)?.message || '').includes('需要先验证身份')) {
      withProof(() => void runKey())
      return
    }
    throw e
  } finally {
    keyDlg.loading = false
  }
}

const keyRun = () => {
  // 修改路径与上号同一道 Vertex JSON 校验（留空 = 保持密钥时跳过）
  const key = String(keyDlg.model.key ?? '').trim()
  if (key && channelTypeOf(keyDlg.type).id === 41 && keyDlg.model.vertexKeyType !== 'api_key') {
    const parts = key.split(/\r?\n/).map(s => s.trim()).filter(Boolean)
    for (let i = 0; i < parts.length; i++) {
      try { JSON.parse(parts[i]) } catch {
        ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: i + 1 }))
        return
      }
    }
  }
  if (props.admin) {
    withProof(() => void runKey())
  } else {
    void runKey()
  }
}

// 渠道测试：行内弹窗（设计 §5.2 的共享面板）
const test = reactive({ visible: false, channel: null as ChannelItem | null })

const openTest = (row: ChannelItem) => {
  test.channel = row
  test.visible = true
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
// 「!」状态警示的说明：远端回填的 status_reason 优先（登录凭据接入的站点多为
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

/* Vertex 服务账号 JSON 的上传区：new-api 同款虚线拖放区观感 */
.key-upload-zone {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  padding: 10px 0;
  margin-top: 6px;
  border: 1px dashed var(--el-border-color);
  border-radius: 6px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  cursor: pointer;
  transition: border-color 0.2s, color 0.2s;

  &:hover {
    border-color: var(--el-color-primary);
    color: var(--el-color-primary);
  }
}
</style>
