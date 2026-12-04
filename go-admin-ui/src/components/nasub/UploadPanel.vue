<template>
  <!-- 添加供货/上号（匹配口径）：不再选站点与模板——渠道分类 + 模型是主键，
       提交后由后端按「请求模型 ∩ 启用模板模型」挑模板，每个交集非空的模板
       落一条渠道（配置存主表，渠道挂 supply_id 作子表）。Tab 双口径与
       new-api 渠道创建对齐：批量上传（聚合）= 多密钥并成一把（multi_to_single，
       策略随机/轮询），单个上传 = 单密钥。供应商工作台（/portal/upload）与
       供货管理后台（/nasub/admin/upload）共用本面板，差异只在结果卡的
       「去渠道列表」去向与按钮文案（admin prop）。 -->
  <div class="upload-page">
    <!-- 提交后的结果卡：只说创建了几个渠道 + 推送进度，不显示命中了哪些
         模板/站点（供应商可见面不透模板信息；失败只报数量不点名） -->
    <div v-if="result.visible" class="result-card">
      <div class="result-head">
        <el-icon class="result-icon"><CircleCheckFilled /></el-icon>
        <div>
          <div class="result-title">{{ $t('nasub.upload.resultTitle', { count: okCount, deduped: 0 }) }}</div>
          <div class="result-batch">
            {{ $t('nasub.upload.resultBatch', { label: result.label }) }}
            <template v-if="failedCount > 0">
              · {{ $t('nasub.upload.resultFailed', { failed: failedCount }) }}
            </template>
          </div>
        </div>
      </div>

      <!-- 已落库渠道的推送进度（结果卡轮询；失败的命中不产生渠道行） -->
      <el-table v-if="result.ids.length > 0" :data="result.rows" row-key="id" size="small">
        <el-table-column :label="$t('nasub.channels.channelId')" prop="id" width="110" />
        <el-table-column :label="$t('nasub.channels.pushState')" min-width="120">
          <template #default="{ row }">
            <StatusTag :label-key="statusLabelKey(row)" :tag="statusTag(row)" />
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.channels.testActions')" width="110">
          <template #default="{ row }">
            <el-button
              v-if="row.push_state === 'failed'"
              link
              type="warning"
              size="small"
              @click="retryRow(row)"
            >{{ $t('nasub.channels.retry') }}</el-button>
            <el-button
              v-else-if="row.push_state === 'done'"
              link
              type="primary"
              size="small"
              @click="testRow(row)"
            >{{ $t('nasub.channels.test') }}</el-button>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
      </el-table>
      <div class="result-actions">
        <el-button @click="continueAdd">{{ $t('nasub.upload.continue') }}</el-button>
        <el-button type="primary" @click="goChannels">{{ $t(props.admin ? 'nasub.upload.goChannelsAdmin' : 'nasub.upload.goChannels') }}</el-button>
      </div>
    </div>

    <!-- 表单卡 -->
    <div v-else class="form-card">
      <div class="page-head">
        <div>
          <h2 class="page-title">{{ $t('nasub.upload.title') }}</h2>
          <p class="page-sub">{{ $t('nasub.upload.subtitle') }}</p>
        </div>
      </div>

      <!-- 双 Tab（与 new-api 渠道创建模式对齐）：批量=多密钥聚合一条渠道，
           单个=一把密钥；模式由 Tab 决定，不给切换 -->
      <el-tabs v-model="activeTab" class="upload-tabs">
        <el-tab-pane name="batch" :disabled="singleOnly">
          <template #label>{{ $t('nasub.upload.tabBatch') }}</template>
          <div class="tab-hint">{{ $t('nasub.upload.tabBatchHint') }}</div>
        </el-tab-pane>
        <el-tab-pane name="single">
          <template #label>{{ $t('nasub.upload.tabSingle') }}</template>
          <div class="tab-hint">{{ $t('nasub.upload.tabSingleHint') }}</div>
        </el-tab-pane>
      </el-tabs>

      <!-- 左右分栏：左=渠道分类 → 模型（必选）→ 标识（可选）→ 高级选项，
           右=随所选分类的配置（类型说明、类型附加字段、密钥） -->
      <div class="upload-grid">
        <div class="pane">
          <!-- 渠道分类：启用模板跨站点聚合出的类型卡片（该类型有启用模板才
               出现）；推送目标（站点/分组/地址）由后端按交集在这些模板里挑 -->
          <CategoryPicker
            v-model:type-id="pickedType"
            :types="types"
          />
          <div v-if="typeTouched && pickedType === 0" class="form-hint type-required">
            {{ $t('nasub.upload.typeRequired') }}
          </div>

          <!-- 模型（必选）：候选 = 所选分类下启用模板模型的并集；提交后按
               交集匹配，选得越准命中越准 -->
          <el-form-item
            :label="$t('nasub.upload.modelsPicker')"
            class="models-item"
            required
            :error="modelsTouched && !modelsOk ? t('nasub.upload.modelsRequired') : ''"
          >
            <el-select
              v-model="pickedModels"
              multiple
              filterable
              collapse-tags
              collapse-tags-tooltip
              :placeholder="$t('nasub.upload.modelsPh')"
              :disabled="pickedType === 0"
              @update:model-value="modelsTouched = true"
            >
              <el-option v-for="m in candidateModels" :key="m" :label="m" :value="m" />
            </el-select>
            <div class="form-hint">{{ $t('nasub.upload.modelsHint') }}</div>
          </el-form-item>

          <el-form-item :label="$t('nasub.upload.label')" class="label-item">
            <el-input
              v-model="label"
              maxlength="40"
              :placeholder="$t('nasub.upload.labelPh')"
              clearable
            >
              <template #suffix><el-icon><PriceTag /></el-icon></template>
            </el-input>
            <div class="form-hint">{{ $t('nasub.upload.labelHint') }}</div>
          </el-form-item>

          <!-- 高级选项：模型映射 + RPM 保护 + 出口代理（匹配口径代理只收
               共用一行——命中数由系统算出，没有可对应的行序）。内容包单一
               根容器：rolldown 会吞平铺的 form-item（同 ProviderFields） -->
          <el-collapse v-if="pickedType > 0" class="advanced-collapse">
            <el-collapse-item name="advanced">
              <template #title>
                <span>{{ $t('nasub.upload.advanced') }}</span>
              </template>

              <div class="adv-stack">
                <el-form-item :label="$t('nasub.upload.modelMapping')" class="mm-item">
                  <CodeJsonEditor
                    v-model="modelMapping"
                    :rows="4"
                    :templates="mmDefaults"
                  />
                  <div class="form-hint">{{ $t('nasub.upload.modelMappingHint') }}</div>
                </el-form-item>

                <div class="rpm-block">
                  <div class="rpm-switch-row">
                    <el-switch v-model="rpmEnabled" />
                    <span class="rpm-switch-label">{{ $t('nasub.upload.rpmEnable') }}</span>
                  </div>
                  <template v-if="rpmEnabled">
                    <el-form-item :label="$t('nasub.upload.rpmCap')" class="rpm-item">
                      <el-input-number v-model="rpmLimit" :min="0" :max="1000000" :step="100" controls-position="right" />
                      <span class="form-hint">{{ $t('nasub.upload.rpmCapHint') }}</span>
                    </el-form-item>
                    <el-form-item :label="$t('nasub.upload.rpmRamp')" class="rpm-item">
                      <el-input-number v-model="rpmRamp" :min="0" :max="60" :step="1" controls-position="right" />
                      <span class="form-hint">{{ $t('nasub.upload.rpmRampHint') }}</span>
                    </el-form-item>
                  </template>
                </div>

                <el-form-item :label="$t('nasub.upload.proxyLabel')" class="proxy-item">
                  <div class="proxy-toolbar">
                    <el-button link type="primary" size="small" @click="fillProxyExample">
                      {{ $t('nasub.upload.fillExample') }}
                    </el-button>
                  </div>
                  <el-input
                    v-model="proxyRaw"
                    type="textarea"
                    :rows="2"
                    :placeholder="$t('nasub.upload.proxyPh')"
                  />
                  <div class="form-hint">{{ $t('nasub.upload.proxyHint') }}</div>
                </el-form-item>
              </div>
            </el-collapse-item>
          </el-collapse>
        </div>

        <div class="pane">
          <!-- 类型说明：密钥格式或「地址随模板下发」 -->
          <el-alert
            v-if="typeHint"
            type="info"
            :closable="false"
            class="type-hint"
          >
            <div class="alert-body">{{ typeHint }}</div>
          </el-alert>
          <el-alert v-else type="info" :closable="false" class="type-hint">
            <div class="alert-body">{{ $t('nasub.upload.typeNoUrlHint') }}</div>
          </el-alert>

          <!-- 类型附加字段：schema 驱动，随密钥走（Azure 地址 / AWS 密钥类型 /
               Vertex 区域…）；模板基线由后端按命中模板合并，这里只填请求侧 -->
          <div v-if="channelFields.length > 0" class="provider-fields">
            <ProviderFields
              :fields="channelFields"
              :model="providerModel"
              template-other=""
              @set="onFieldSet"
            />
          </div>

          <!-- 密钥在分类与模型之后（先定目标，再贴账号）；批量=多行聚合，单个=单行 -->
          <div class="mode-row">
            <span class="mode-label">{{ activeTab === 'batch' ? $t('nasub.upload.keyListLabel') : $t('nasub.upload.keySingleLabel') }}</span>
            <ChannelKeyInput
              v-if="activeTab === 'batch'"
              v-model:content="keyRaw"
              v-model:multi-key-mode="multiKeyMode"
              mode="multi_to_single"
              batch-only
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-hint="currentType.keyHintKey ? t(currentType.keyHintKey) : ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="singleOnly"
            />
            <ChannelKeyInput
              v-else
              v-model:content="keyRaw"
              mode="single"
              hide-mode
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-hint="currentType.keyHintKey ? t(currentType.keyHintKey) : ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="singleOnly"
            />
          </div>
        </div>
      </div>

      <div class="submit-row">
        <el-button :disabled="submitting" @click="resetForm">{{ $t('nasub.upload.reset') }}</el-button>
        <el-button type="primary" :loading="submitting" :disabled="!ready" @click="submit">
          {{ $t('nasub.upload.submit') }}
        </el-button>
      </div>
    </div>

    <!-- proof 弹窗（供应商免；会话过期被拒时回退补验。管理员侧由后端
         强制，提交被拒后在这里补验重跑） -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />

    <!-- 结果卡 / 详情入口的渠道测试 -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CircleCheckFilled, PriceTag } from '@element-plus/icons-vue'

import CategoryPicker from '@/components/nasub/CategoryPicker.vue'
import ChannelKeyInput from '@/components/nasub/ChannelKeyInput.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ProviderFields from '@/components/nasub/ProviderFields.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import StatusTag from '@/components/nasub/StatusTag.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import {
  buildMatchPayload, scanKeys, vertexJsonBadAt
} from '@/constants/channelKeyMode'
import { isPushing } from '@/constants/channelStatus'
import {
  blankProviderModel, buildExtra, channelTypeOf, providerFieldsReady
} from '@/constants/nasubChannelTypes'
import {
  addChannel, listChannelTypes, listChannels, retryPlacement,
  type ChannelItem, type ChannelMatchOutcome, type ChannelTypeView
} from '@/api/nasub'

/**
 * 添加供货/上号共享面板（匹配口径）：Tab 双口径与 new-api 渠道创建对齐——
 * 批量上传（聚合）= 多密钥并成一把（multi_to_single，随机/轮询策略），单个
 * 上传 = 一把密钥（single）。目标选择只剩渠道分类（启用模板跨站点聚合的
 * 类型卡片）+ 模型多选（该分类启用模板模型的并集）；提交后由后端按「请求
 * 模型 ∩ 启用模板模型」挑模板，每个交集非空的模板落一条渠道：配置存主表
 * （nasub_supply），渠道挂 supply_id 作子表，逐命中回执在结果卡。治理红线
 * 不变：没有地址输入（Azure 逐资源地址随密钥走）、模型只能选启用模板清单
 * 里出现过的名字、提交体由后端按命中模板合并基线。
 *
 * 两侧入口共用：供应商工作台 /portal/upload（供应商免 proof）与供货管理
 * 后台 /nasub/admin/upload（管理员保留二次验证，被拒后回退补验重跑）；
 * admin prop 只切结果卡的「去渠道列表」去向与按钮文案。
 */
const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const router = useRouter()
const { t } = useI18n()

// ---- 可选方案（各取一次，失败可重试）----
const types = ref<ChannelTypeView[]>([])

async function loadOnce() {
  const typesRes = await listChannelTypes()
  types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
}
void loadOnce()

// ---- Tab 与目标选择：分类必选、模型必选，模板由后端按交集挑 ----
const activeTab = ref<'batch' | 'single'>('single')
const pickedType = ref(0)
const typeTouched = ref(false)
const pickedModels = ref<string[]>([])
const modelsTouched = ref(false)
const providerModel = reactive<Record<string, unknown>>({})

/** 模式由 Tab 决定：批量 = 多密钥聚合（multi_to_single），单个 = single。 */
const mode = computed(() => (activeTab.value === 'batch' ? 'multi_to_single' : 'single'))
const multiKeyMode = ref('random')

/** 所选分类下启用模板的模型并集（去重保序）——模型多选的候选源。 */
const candidateModels = computed(() => {
  const out: string[] = []
  for (const tp of types.value.filter(tp => tp.type === pickedType.value)) {
    for (const m of (tp.models || '').split(',').map(s => s.trim()).filter(Boolean)) {
      if (!out.includes(m)) out.push(m)
    }
  }
  return out
})

const currentType = computed(() => channelTypeOf(pickedType.value))
const isVertex = computed(() => currentType.value.id === 41)
const vertexApiKeyMode = computed(() => isVertex.value && providerModel.vertexKeyType === 'api_key')
const vertexJsonMode = computed(() => isVertex.value && !vertexApiKeyMode.value)
// Codex 渠道后端只收单个（typeCodex=57），与 Vertex API 密钥一并强制单个：
// 聚合 Tab 停用、自动回到单个
const singleOnly = computed(() => vertexApiKeyMode.value || pickedType.value === 57)

watch(singleOnly, only => {
  if (only && activeTab.value === 'batch') activeTab.value = 'single'
})

watch(activeTab, () => {
  // 换 Tab 即换密钥口径（聚合多行 ↔ 单行单把），已贴内容不作跨口径沿用
  keyRaw.value = ''
})

/** 类型附加字段：随所选分类的 schema；模板基线由后端按命中模板合并。 */
const channelFields = computed(() => currentType.value.fields)

const typeHint = computed(() =>
  currentType.value.keyHintKey ? t(currentType.value.keyHintKey) : '')

// ---- 密钥（无模式切换：模式由 Tab 决定） ----
const keyRaw = ref('')

const keyCount = computed(() => {
  if (!keyRaw.value.trim()) return 0
  // 单个上传 = 一把密钥（Vertex JSON 也是一段完整对象）
  if (activeTab.value === 'single') return 1
  if (vertexJsonMode.value) {
    let n = 0
    for (const line of keyRaw.value.split(/\r?\n/)) {
      const s = line.trim()
      if (!s) continue
      try {
        JSON.parse(s)
        n++
      } catch { /* 半截输入不计 */ }
    }
    return n
  }
  return scanKeys(keyRaw.value).count
})

const keyOk = computed(() => keyCount.value > 0 && (activeTab.value === 'batch' ? keyCount.value <= 50 : true))

// ---- 模型映射 / 出口代理 / RPM 保护 ----
const modelMapping = ref('')
const rpmEnabled = ref(false)
const rpmLimit = ref(1000)
const rpmRamp = ref(5)
const proxyRaw = ref('')

/** 映射编辑器的按钮组：没有模板基线可选（基线由后端按命中模板合并），
 *  「填入示例」恒在——给一个可改的样例。 */
const mmDefaults = computed(() => [
  { label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' }
])

/** 代理示例（socks5 口径）：「填入示例」按钮带入，可改可清空。 */
const PROXY_EXAMPLE = 'socks5://127.0.0.1:1080'
const fillProxyExample = () => { proxyRaw.value = PROXY_EXAMPLE }

const proxyLines = computed(() =>
  proxyRaw.value.split(/\r?\n/).map(s => s.trim()).filter(Boolean))

function onFieldSet(key: string, value: unknown) {
  providerModel[key] = value
}

/** 换分类后按 schema 重置动态字段、模型选择与映射（标识保留）。 */
watch(pickedType, () => {
  typeTouched.value = true
  pickedModels.value = []
  modelsTouched.value = false
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  keyRaw.value = ''
  modelMapping.value = ''
  resetRelay()
})

/** RPM 回到默认（关闭保护、上限 1000、爬坡 5 分钟）；代理从零填写。 */
function resetRelay() {
  rpmEnabled.value = false
  rpmLimit.value = 1000
  rpmRamp.value = 5
  proxyRaw.value = ''
}

// ---- 提交 ----
const label = ref('')
const submitting = ref(false)

const modelsOk = computed(() => pickedModels.value.length > 0)

const ready = computed(() =>
  pickedType.value > 0 && modelsOk.value && keyOk.value &&
  providerFieldsReady(channelFields.value, providerModel))

const { proof, withProof, proofRun } = useProof('channel.save')

async function runSubmit(token: string) {
  submitting.value = true
  try {
    // 类型附加配置 + 高级选项的模型映射（模板基线由服务端按命中模板补缺）
    const extra = { ...(buildExtra(channelFields.value, providerModel) ?? {}) }
    const mm = modelMapping.value.trim()
    if (mm) extra.model_mapping = mm
    const payload = buildMatchPayload({
      type: pickedType.value,
      label: label.value,
      key: keyRaw.value,
      mode: mode.value,
      multiKeyMode: multiKeyMode.value,
      models: pickedModels.value,
      proxy: proxyRaw.value,
      rpm_limit: rpmEnabled.value ? rpmLimit.value : 0,
      rpm_ramp_minutes: rpmEnabled.value ? rpmRamp.value : 0,
      extra
    })
    const res = await addChannel(payload, token)
    const data = (res.data ?? {}) as { ids?: number[]; label?: string; deduped?: number; matches?: ChannelMatchOutcome[] }
    startResult(data.matches ?? [], data.ids ?? [], data.label ?? label.value.trim())
  } catch(e) {
    // 供应商免 proof：会话过期被拒时回退补验（同旧上号表单）；管理员本就
    // 每次提交都要 proof，被拒后弹窗补验、动作自动重跑
    if (String((e as Error)?.message || '').includes(PROOF_REJECTED)) {
      withProof(retryToken => void runSubmit(retryToken))
      return
    }
    throw e
  } finally {
    submitting.value = false
  }
}

function submit() {
  typeTouched.value = true
  modelsTouched.value = true
  // 匹配口径代理只有共用一行：多行没有可对应的命中序，弹窗拦截
  if (proxyLines.value.length > 1) {
    void ElMessageBox.alert(
      t('nasub.upload.proxySingleLine'),
      t('common.notice'),
      { confirmButtonText: t('common.dialogConfirm'), type: 'warning' }
    )
    return
  }
  // 就地校验先于请求：Vertex JSON 逐段、聚合上限 50（与后端同口径）
  if (vertexJsonMode.value) {
    const bad = vertexJsonBadAt(keyRaw.value)
    if (bad > 0) {
      ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: bad }))
      return
    }
  }
  if (activeTab.value === 'batch' && keyCount.value > 50) {
    ElMessage.error(t('nasub.upload.tooMany'))
    return
  }
  void runSubmit('')
}

// ---- 结果卡：逐命中回执 + 轮询本批渠道的推送状态，全部落定或超时即停 ----
const result = reactive({
  visible: false, label: '',
  ids: [] as number[],
  matches: [] as ChannelMatchOutcome[],
  rows: [] as ChannelItem[],
  timer: null as ReturnType<typeof setInterval> | null,
  startedAt: 0
})

const okCount = computed(() => result.matches.filter(m => m.ok).length)
const failedCount = computed(() => result.matches.filter(m => !m.ok).length)

function startResult(matches: ChannelMatchOutcome[], ids: number[], label: string) {
  result.visible = true
  result.matches = matches
  result.ids = ids
  result.label = label
  result.rows = []
  result.startedAt = Date.now()
  void pollResult()
  result.timer = setInterval(() => void pollResult(), 5000)
}

async function pollResult() {
  try {
    const res = await listChannels({ name: result.label, pageIndex: 1, pageSize: 200 })
    const list = ((res.data as unknown as { list: ChannelItem[] }).list) ?? []
    const want = new Set(result.ids)
    result.rows = list.filter(r => want.has(r.id))
    const settled = result.rows.length > 0 && !result.rows.some(r => isPushing(r))
    if (settled || Date.now() - result.startedAt > 120000) stopPoll()
  } catch { /* 单次轮询失败不打断，下个周期再试 */ }
}

function stopPoll() {
  if (result.timer) {
    clearInterval(result.timer)
    result.timer = null
  }
}

onBeforeUnmount(stopPoll)

function statusLabelKey(row: ChannelItem): string {
  if (row.push_state === 'done') return 'nasub.channels.pushDone'
  return ({
    failed: 'nasub.channels.pushFailed', partial: 'nasub.channels.pushPartial',
    pushing: 'nasub.channels.pushPushing', pending: 'nasub.channels.pushPending'
  } as Record<string, string>)[row.push_state] ?? 'nasub.channels.pushPending'
}

function statusTag(row: ChannelItem): 'success' | 'info' | 'warning' | 'danger' {
  return row.push_state === 'done' ? 'success' : row.push_state === 'failed' ? 'danger' : 'warning'
}

// ---- 结果卡上的行动作 ----
const test = reactive<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

function testRow(row: ChannelItem) {
  test.channel = row
  test.visible = true
}

async function retryRow(row: ChannelItem) {
  const poolId = row.placements?.[0]?.pool_id
  if (!poolId) return
  await retryPlacement(row.id, poolId)
  ElMessage.success(t('nasub.channels.retryOk'))
  void pollResult()
}

// ---- 结果卡的动作与重置 ----
function continueAdd() {
  stopPoll()
  result.visible = false
  keyRaw.value = ''
  label.value = ''
  modelMapping.value = ''
  resetRelay()
  Object.assign(providerModel, blankProviderModel(channelFields.value))
}

/** 结果卡的「去渠道列表」：供应商回工作台「我的渠道」，管理员回后台
 *  「渠道管理」（菜单路径即路由路径，与种子一致）。 */
function goChannels() {
  void router.push({ path: props.admin ? '/nasub/admin/channels' : '/portal/channels', query: result.label ? { keyword: result.label } : {}})
}

function resetForm() {
  keyRaw.value = ''
  label.value = ''
  modelMapping.value = ''
  resetRelay()
  Object.assign(providerModel, blankProviderModel(channelFields.value))
}
</script>

<style lang="scss" scoped>
.upload-page { max-width: 1180px; }

.form-card,
.result-card {
  padding: 20px 24px;
  background: var(--el-bg-color);
  border-radius: 6px;
  border: 1px solid var(--el-border-color-lighter);
}

.page-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  margin-bottom: 12px;
}

.page-title {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.page-sub {
  margin: 6px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.alert-body {
  font-size: 13px;
  line-height: 1.6;
}

.mode-row { margin-bottom: 16px; }

.mode-label {
  display: block;
  margin-bottom: 8px;
  font-weight: 600;
  font-size: 13px;
}

// Tab 双口径（与 new-api 渠道创建模式对齐）；提示行随 Tab 内容常驻
.upload-tabs {
  margin-bottom: 16px;

  :deep(.el-tabs__header) { margin-bottom: 0; }
}

.tab-hint {
  padding: 8px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}

// 左右分栏（11/13 配比）；窄屏退化为单栏
.upload-grid {
  display: grid;
  grid-template-columns: minmax(0, 11fr) minmax(0, 13fr);
  gap: 24px;
  align-items: start;

  @media (max-width: 900px) {
    grid-template-columns: 1fr;
  }
}

.pane { min-width: 0; }

.type-required { color: var(--el-color-danger); }

.models-item {
  margin-top: 16px;
  width: 100%;
}

.label-item {
  margin-top: 4px;
  width: 100%;
}

.type-hint { margin-bottom: 12px; }

.provider-fields { margin-bottom: 12px; }

// 高级选项折叠面板（ChannelEditDialog 同款口径）。面板内字段改为
// 「标题在上、控件在下」的纵排，hint 跟在控件下方
.advanced-collapse {
  width: 100%;

  :deep(.el-collapse-item__content) { padding-bottom: 8px; }

  :deep(.el-collapse-item__header) { font-size: 13px; }

  .adv-stack {
    display: flex;
    flex-direction: column;
    align-items: stretch;
  }

  :deep(.el-form-item) {
    display: block;
    width: 100%;
  }

  :deep(.el-form-item__label) {
    display: flex;
    justify-content: flex-start;
    width: 100%;
    height: auto;
    margin-bottom: 8px;
    line-height: 20px;
  }

  :deep(.el-form-item__content) {
    display: flex;
    flex-direction: column;
    align-items: stretch;

    .form-hint { margin-left: 0; margin-top: 4px; }
  }
}

.mm-item { margin-top: 12px; }

.rpm-block {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--el-border-color-lighter);
}

.rpm-switch-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.rpm-switch-label {
  font-size: 13px;
  color: var(--el-text-color-primary);
}

.rpm-item :deep(.el-input-number) { width: 160px; }

.proxy-item { margin-top: 12px; }

.proxy-toolbar {
  display: flex;
  justify-content: flex-end;
  width: 100%;
}

.submit-row {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--el-border-color-lighter);
}

// 结果卡
.result-head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  margin-bottom: 14px;
}

.result-icon {
  margin-top: 2px;
  color: var(--el-color-success);
  font-size: 22px;
}

.result-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.result-batch {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.result-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 14px;
}

.muted { color: var(--el-text-color-secondary); }
</style>
