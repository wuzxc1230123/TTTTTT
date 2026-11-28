<template>
  <PageContainer>
    <!-- 添加供货：左右分栏（tokenrio「渠道分类→变体」同款流程）——左栏
         渠道分类 → 渠道模板 → 标识（必填） → 高级选项（模型范围），右栏
         类型说明、类型附加字段与密钥。批量上传口径：一行一把密钥；标识
         同批共享，提交后原地看推送进度。 -->
    <div class="upload-page">
      <!-- 提交后的结果卡：逐渠道推送状态，全部落定前每 5 秒刷新 -->
      <div v-if="result.visible" class="result-card">
        <div class="result-head">
          <el-icon class="result-icon"><CircleCheckFilled /></el-icon>
          <div>
            <div class="result-title">
              {{ $t(result.deduped > 0 ? 'nasub.upload.resultDeduped' : 'nasub.upload.resultTitle',
                    { count: result.ids.length, deduped: result.deduped }) }}
            </div>
            <div class="result-batch">
              {{ $t('nasub.upload.resultBatch', { label: result.label }) }}
              <template v-if="resultTemplate"> · {{ resultTemplate.template_name }} · {{ poolNameOf(resultTemplate.pool_id) }}</template>
            </div>
          </div>
        </div>
        <el-table :data="result.rows" row-key="id" size="small">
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
          <el-button type="primary" @click="goChannels">{{ $t('nasub.upload.goChannels') }}</el-button>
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

        <!-- 左右分栏（tokenrio 同款口径）：左=站点→渠道分类→渠道模板→
             标识→高级选项，右=随所选模板的配置（类型说明、类型附加字段、
             密钥）。批量上传口径：密钥常驻多行（一行一把，模式由页面按
             内容自动适配） -->
        <div class="upload-grid">
          <div class="pane">
            <!-- 第一步选站点，第二步选渠道分类，第三步选渠道模板（= 方案/
                 账号）。站点与分类只绑 @update（落值在 onPick 里做，切换
                 直接生效不弹确认）；v-model 与 @update 同监听一个事件时
                 v-model 先执行，onPick 的「值相同即返回」守卫会把它变成
                 死代码——自动选模板因此失效，不能两个都绑 -->
            <ChannelTypePicker
              :pool-id="pickedPool"
              :type-id="pickedType"
              v-model:template-id="pickedTemplate"
              :types="types"
              :pools="pools"
              @update:pool-id="onPickPool"
              @update:type-id="onPickType"
            />
            <div v-if="typeTouched && pickedType === 0" class="form-hint type-required">
              {{ $t('nasub.upload.typeRequired') }}
            </div>
            <div v-else-if="typeTouched && pickedTemplate === 0" class="form-hint type-required">
              {{ $t('nasub.upload.templateRequired') }}
            </div>

            <el-form-item
              :label="$t('nasub.upload.label')"
              class="label-item"
              required
              :error="labelTouched && !labelOk ? t('nasub.upload.labelRequired') : ''"
            >
              <el-input
                v-model="label"
                maxlength="40"
                :placeholder="$t('nasub.upload.labelPh')"
                clearable
                @update:model-value="labelTouched = true"
              >
                <template #suffix><el-icon><PriceTag /></el-icon></template>
              </el-input>
              <div class="form-hint">{{ $t('nasub.upload.labelHint') }}</div>
            </el-form-item>

            <!-- 高级选项（tokenrio 同款折叠面板，与分类/模板同栏）：内联
                 模型范围（默认全选口径，提交不带 models）+ 模型映射（模板
                 基线带入可编辑）+ RPM 保护 + 出口代理（模板基线带入；1 行
                 =所有 key 共用，多行=与密钥逐行对应）。未选模板时整块
                 不出：模型清单/基线都还不存在，不渲染「全部 0 个模型」
                 这种误导性摘要 -->
            <el-collapse v-if="pickedTemplate > 0" class="advanced-collapse">
              <el-collapse-item name="advanced">
                <template #title>
                  <span>{{ $t('nasub.upload.advanced') }}</span>
                  <el-tag v-if="modelRange === null" size="small" type="info" class="adv-chip" disable-transitions>
                    {{ $t('nasub.upload.modelRangeBtnAll', { count: templateModels.length }) }}
                  </el-tag>
                  <el-tag v-else size="small" class="adv-chip" disable-transitions>
                    {{ $t('nasub.upload.modelRangeBtnCustom', { picked: modelRange.length, total: templateModels.length }) }}
                  </el-tag>
                </template>
                <ModelRangePanel v-model:selected="modelRange" :models="templateModels" />

                <!-- 模型映射：JSON 代码编辑器；模板基线作初始值带入（可编辑
                     可清空），「填入默认选项」一键恢复模板配置的映射基线。
                     说明随基线有无切换：模板没配映射时不渲染按钮，也不该
                     提一个不存在的按钮 -->
                <el-form-item :label="$t('nasub.upload.modelMapping')" class="mm-item">
                  <CodeJsonEditor
                    v-model="modelMapping"
                    :rows="4"
                    :templates="mmDefaults"
                  />
                  <div class="form-hint">
                    {{ mmDefaults.length > 0
                       ? $t('nasub.upload.modelMappingHintBaseline')
                       : $t('nasub.upload.modelMappingHint') }}
                  </div>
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
                 Vertex 区域…）；模板已提供区域/版本时对应字段降为选填 -->
            <div v-if="channelFields.length > 0" class="provider-fields">
              <ProviderFields
                :fields="channelFields"
                :model="providerModel"
                :template-other="template?.other || ''"
                @set="onFieldSet"
              />
            </div>

            <!-- 密钥在分类与模板之后（先定目标，再贴账号）；批量口径一行一把 -->
            <div class="mode-row">
              <span class="mode-label">{{ $t('nasub.upload.keyListLabel') }}</span>
              <ChannelKeyInput
                v-model:content="keyRaw"
                v-model:mode="mode"
                batch-only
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
    </div>

    <!-- proof 弹窗（供应商免；会话过期被拒时回退补验） -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />

    <!-- 结果卡 / 详情入口的渠道测试 -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CircleCheckFilled, PriceTag } from '@element-plus/icons-vue'

import PageContainer from '@/components/PageContainer/index.vue'
import ChannelTypePicker from '@/components/nasub/ChannelTypePicker.vue'
import ChannelKeyInput from '@/components/nasub/ChannelKeyInput.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ModelRangePanel from '@/components/nasub/ModelRangePanel.vue'
import ProviderFields from '@/components/nasub/ProviderFields.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import StatusTag from '@/components/nasub/StatusTag.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import { useProof, PROOF_REJECTED } from '@/composables/useProof'
import {
  autoMode, buildUploadPayload, scanKeys, vertexJsonBadAt,
  type UploadMode
} from '@/constants/channelKeyMode'
import { isPushing } from '@/constants/channelStatus'
import {
  blankProviderModel, buildExtra, channelTypeOf, providerFieldsReady
} from '@/constants/nasubChannelTypes'
import {
  addChannel, listChannelTypes, listChannels, listPoolNames, retryPlacement,
  type ChannelItem, type ChannelTypeView
} from '@/api/nasub'

/**
 * 添加供货页（供应商工作台）：左右分栏——左栏先选站点、再选渠道分类、
 * 后选渠道模板（= 方案/账号，三级递进收窄），填标识（必填，
 * 页面前端强制；后端 autoLabel 仅兜底 API 调用方），高级选项（内联模型
 * 范围 + 模型映射）同栏；右栏填随所选模板的配置：类型附加字段、密钥。批量上传
 * 口径：密钥常驻多行（一行一把，一个密钥一个渠道），模式由页面按内容
 * 自动适配（Codex/Vertex API 密钥等单密钥类型自动回落单个，对齐后端
 * 红线）；多密钥聚合不在本页提供。提交后原地展示每个渠道的推送状态
 * （结果卡轮询）。治理红线不变：没有地址输入（Azure 逐资源地址随密钥
 * 走）、模型只能选模板清单的子集、提交体由后端按模板合并基线。
 */
defineOptions({ name: 'NaSubPortalUpload' })

const router = useRouter()
const { t } = useI18n()

// ---- 可选方案与站点（各取一次，失败可重试） ----
const types = ref<ChannelTypeView[]>([])
const pools = ref<{ id: number; name: string; accept_new: boolean; enabled?: boolean }[]>([])

async function loadOnce() {
  const [typesRes, poolsRes] = await Promise.all([listChannelTypes(), listPoolNames()])
  types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
  pools.value = ((poolsRes as unknown as { data: { id: number; name: string; accept_new: boolean }[] }).data) ?? []
}
void loadOnce()

function poolNameOf(poolId: number): string {
  return pools.value.find(p => p.id === poolId)?.name ?? `#${poolId}`
}

// ---- 选择状态：站点 → 渠道分类 → 渠道模板 ----
const pickedPool = ref(0)
const pickedType = ref(0)
const typeTouched = ref(false)
const pickedTemplate = ref(0)
const providerModel = reactive<Record<string, unknown>>({})

const template = computed(() => types.value.find(tp => tp.template_id === pickedTemplate.value))
const templateModels = computed(() =>
  (template.value?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const currentType = computed(() => channelTypeOf(pickedType.value))
const isVertex = computed(() => currentType.value.id === 41)
const vertexApiKeyMode = computed(() => isVertex.value && providerModel.vertexKeyType === 'api_key')
const vertexJsonMode = computed(() => isVertex.value && !vertexApiKeyMode.value)
// Codex 渠道后端只收单个（typeCodex=57），与 Vertex API 密钥一并自动回落单个
const singleOnly = computed(() => vertexApiKeyMode.value || pickedType.value === 57)

/** 模板已提供区域/版本（extra.other 基线）时，Vertex 地区、Azure 版本降为选填。 */
const channelFields = computed(() => {
  const fields = currentType.value.fields
  if (template.value?.other) {
    return fields.map(f => (f.key === 'other' && f.required ? { ...f, required: false } : f))
  }
  return fields
})

const typeHint = computed(() =>
  currentType.value.keyHintKey ? t(currentType.value.keyHintKey) : '')

// ---- 密钥与模式（批量页：模式只由页面按内容自动适配，不暴露切换） ----
const keyRaw = ref('')
const mode = ref<UploadMode>('single')

watch([keyRaw, vertexApiKeyMode, vertexJsonMode], () => {
  mode.value = autoMode(keyRaw.value, { singleOnly: singleOnly.value, vertexJson: vertexJsonMode.value })
})

// ---- 模型范围（高级选项内联面板）与模型映射 / 出口代理 / RPM 保护 ----
const modelRange = ref<string[] | null>(null)
const modelMapping = ref('')
const rpmEnabled = ref(false)
const rpmLimit = ref(1000)
const rpmRamp = ref(5)
const proxyRaw = ref('')

/** 映射编辑器的按钮组：「填入默认选项」= 模板配置的映射基线（未配置则
 *  无此按钮）；「填入示例」恒在——给一个可改的样例，供应商不用从零猜
 *  JSON 形状（样例取值与 modelMappingHint 里的举例同一口径）。 */
const mmDefaults = computed(() => {
  const base = template.value?.model_mapping?.trim() ?? ''
  const list: { label: string; value: string }[] = []
  if (base) list.push({ label: t('nasub.upload.vxFillDefault'), value: base })
  list.push({ label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' })
  return list
})

/** 代理示例（socks5 口径）：「填入示例」按钮带入，可改可清空。 */
const PROXY_EXAMPLE = 'socks5://127.0.0.1:1080'
const fillProxyExample = () => { proxyRaw.value = PROXY_EXAMPLE }

const proxyLines = computed(() =>
  proxyRaw.value.split(/\r?\n/).map(s => s.trim()).filter(Boolean))

// 与密钥输入同一口径的行数（Vertex JSON 按完整对象计）
const keyCount = computed(() => {
  if (!keyRaw.value.trim()) return 0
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

// 代理 1 行 = 全批共用；多行必须正好一行一密钥（后端同规则）
const proxyMismatch = computed(() =>
  proxyLines.value.length > 1 && keyCount.value > 0 && proxyLines.value.length !== keyCount.value)

// ---- 换站点/换分类：直接切换并重置派生选择（不弹确认框）；
//      换分类自动选定该站点下该分类的第一个模板 ----
function onPickPool(poolId: number) {
  if (poolId === pickedPool.value) return
  typeTouched.value = true
  pickedPool.value = poolId
  pickedType.value = 0
  pickedTemplate.value = 0
  resetDynamic()
}

function onPickType(typeId: number) {
  if (typeId === pickedType.value) return
  typeTouched.value = true
  pickedType.value = typeId
  pickedTemplate.value = types.value.find(tp => tp.type === typeId && tp.pool_id === pickedPool.value)?.template_id ?? 0
  resetDynamic()
}

/** 换分类后按 schema 重置动态字段与派生选择（标识保留）。 */
function resetDynamic() {
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  keyRaw.value = ''
  mode.value = 'single'
  modelRange.value = null
  modelMapping.value = template.value?.model_mapping?.trim() ?? ''
  resetRelay()
}

/** RPM 回到默认（关闭保护、上限 1000、爬坡 5 分钟）；代理带入模板基线
 *  （模板配置了出口代理即作为默认中继代理，可改可清空）。 */
function resetRelay() {
  rpmEnabled.value = false
  rpmLimit.value = 1000
  rpmRamp.value = 5
  proxyRaw.value = template.value?.proxy?.trim() ?? ''
}

watch(pickedTemplate, () => {
  // 换方案：类型/模型清单可能都变了，动态字段与模型范围按新方案重置
  // （已贴的密钥保留——站点不变时换账号常见）；代理与模型映射按新方案
  // 的模板基线重新带入。
  modelRange.value = null
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  modelMapping.value = template.value?.model_mapping?.trim() ?? ''
  proxyRaw.value = template.value?.proxy?.trim() ?? ''
})

function onFieldSet(key: string, value: unknown) {
  providerModel[key] = value
}

// ---- 提交 ----
const label = ref('')
const labelTouched = ref(false)
const submitting = ref(false)

// 标识强制填写（页面前端强制；后端 autoLabel 只兜底 API 调用方）
const labelOk = computed(() => label.value.trim() !== '')

const keyOk = computed(() => {
  if (keyRaw.value.trim() === '') return false
  if (mode.value === 'single') return true
  const { count } = scanKeys(keyRaw.value)
  return count > 0 && count <= 50
})

const ready = computed(() =>
  pickedTemplate.value > 0 && labelOk.value && keyOk.value &&
  providerFieldsReady(channelFields.value, providerModel))

const { proof, withProof, proofRun } = useProof('channel.save')

async function runSubmit(token: string) {
  submitting.value = true
  try {
    // 类型附加配置 + 高级选项的模型映射（请求值优先，服务端再用模板基线补缺）
    const extra = { ...(buildExtra(channelFields.value, providerModel) ?? {}) }
    const mm = modelMapping.value.trim()
    if (mm) extra.model_mapping = mm
    const payload = buildUploadPayload({
      templateId: pickedTemplate.value,
      label: label.value,
      key: keyRaw.value,
      mode: mode.value,
      // 全选口径不送 models（后端取模板全量）；子集送模板顺序的清单
      models: modelRange.value === null ? undefined : templateModels.value.filter(m => modelRange.value!.includes(m)).join(','),
      proxy: proxyRaw.value,
      rpm_limit: rpmEnabled.value ? rpmLimit.value : 0,
      rpm_ramp_minutes: rpmEnabled.value ? rpmRamp.value : 0,
      extra
    })
    const res = await addChannel(payload, token)
    const data = (res.data ?? {}) as { ids: number[]; label?: string; deduped?: number }
    startResult(data.ids ?? [], data.label ?? label.value.trim(), data.deduped ?? 0, pickedTemplate.value)
  } catch(e) {
    // 供应商免 proof：会话过期被拒时回退补验（同旧上号表单）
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
  // 代理行数与密钥不一致：弹窗拦截，不发请求（行内提示已撤，弹窗是唯一反馈）
  if (proxyMismatch.value) {
    void ElMessageBox.alert(
      t('nasub.upload.proxyMismatch', { proxies: proxyLines.value.length, keys: keyCount.value }),
      t('common.notice'),
      { confirmButtonText: t('common.dialogConfirm'), type: 'warning' }
    )
    return
  }
  // 就地校验先于请求：Vertex JSON 逐段、批量上限 50（与后端同口径）
  if (vertexJsonMode.value) {
    const bad = vertexJsonBadAt(keyRaw.value)
    if (bad > 0) {
      ElMessage.error(t('nasub.channels.tf.keyNotJson', { n: bad }))
      return
    }
  }
  if (mode.value !== 'single' && !vertexJsonMode.value) {
    const { count } = scanKeys(keyRaw.value)
    if (count > 50) {
      ElMessage.error(t('nasub.upload.tooMany'))
      return
    }
  }
  void runSubmit('')
}

// ---- 结果卡：轮询本批渠道的推送状态，全部落定或超时即停 ----
const result = reactive({
  visible: false, label: '', deduped: 0,
  ids: [] as number[],
  rows: [] as ChannelItem[],
  templateId: 0,
  timer: null as ReturnType<typeof setInterval> | null,
  startedAt: 0
})

const resultTemplate = computed(() => types.value.find(tp => tp.template_id === result.templateId))

function startResult(ids: number[], label: string, deduped: number, templateId: number) {
  result.visible = true
  result.ids = ids
  result.label = label
  result.deduped = deduped
  result.templateId = templateId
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
  labelTouched.value = false
  mode.value = 'single'
  modelRange.value = null
  modelMapping.value = template.value?.model_mapping?.trim() ?? ''
  resetRelay()
  Object.assign(providerModel, blankProviderModel(channelFields.value))
}

function goChannels() {
  void router.push({ path: '/portal/channels', query: result.label ? { keyword: result.label } : {}})
}

function resetForm() {
  keyRaw.value = ''
  label.value = ''
  labelTouched.value = false
  mode.value = 'single'
  modelRange.value = null
  modelMapping.value = template.value?.model_mapping?.trim() ?? ''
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

.label-alert { margin-bottom: 16px; }

.alert-title {
  font-weight: 600;
  font-size: 13px;
  margin-bottom: 2px;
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

// 左右分栏（tokenrio 同款 11/13 配比）；窄屏退化为单栏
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

.label-item {
  margin-top: 16px;
  width: 100%;
}

.type-hint { margin-bottom: 12px; }

.provider-fields { margin-bottom: 12px; }

// 高级选项折叠面板（ChannelEditDialog 同款口径）：标题带模型范围摘要。
// 面板内字段改为「标题在上、控件在下」的纵排（弹窗里 label-width=auto
// 的左右布局在窄左栏会把输入框挤成一列残条），hint 跟在控件下方
.advanced-collapse {
  width: 100%;

  :deep(.el-collapse-item__content) { padding-bottom: 8px; }

  :deep(.el-collapse-item__header) { font-size: 13px; }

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

.adv-chip { margin-left: 8px; }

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
