<template>
  <PageContainer>
    <!-- 添加供货：类型卡片一次点选 → 贴密钥 → 提交，独立页取代旧的
         上号弹窗（设计 portal-upload-and-my-channels §3）。标签可不填
         （自动生成，同批共享），密钥模式按粘贴内容自动识别，模型范围与
         多密钥策略收进高级选项，提交后原地看推送进度。 -->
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
          <el-button link type="primary" @click="goChannels">{{ $t('nasub.upload.backToChannels') }}</el-button>
        </div>

        <el-alert type="info" :closable="false" class="label-alert">
          <div class="alert-title">{{ $t('nasub.upload.labelHintTitle') }}</div>
          <div class="alert-body">{{ $t('nasub.upload.labelHintBody') }}</div>
        </el-alert>

        <div class="two-col">
          <div class="col">
            <!-- 第一步选站点，第二步选方案（账号，按渠道类型分组） -->
            <ChannelTargetPicker
              v-model:pool-id="pickedPool"
              v-model:template-id="pickedTemplate"
              :types="types"
              :pools="pools"
              @update:pool-id="onPickPool"
            />
            <div v-if="poolTouched && !pickedPool" class="form-hint type-required">
              {{ $t('nasub.upload.poolRequired') }}
            </div>
            <el-form-item :label="$t('nasub.upload.label')" class="label-item">
              <el-input v-model="label" maxlength="40" :placeholder="$t('nasub.upload.labelPh')" clearable>
                <template #suffix><el-icon><PriceTag /></el-icon></template>
              </el-input>
              <div class="form-hint">{{ $t('nasub.upload.labelAutoNote') }}</div>
            </el-form-item>
          </div>

          <div class="col">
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
              <ProviderFields :fields="channelFields" :model="providerModel" @set="onFieldSet" />
            </div>

            <!-- 模型范围入口（详情在高级弹窗） -->
            <div class="range-row">
              <el-button link type="primary" @click="rangeVisible = true">
                {{ $t('nasub.upload.advanced') }}
              </el-button>
              <el-tag v-if="modelRange === null" size="small" type="info" disable-transitions>
                {{ $t('nasub.upload.modelRangeBtnAll', { count: templateModels.length }) }}
              </el-tag>
              <el-tag v-else size="small" disable-transitions>
                {{ $t('nasub.upload.modelRangeBtnCustom', { picked: modelRange.length, total: templateModels.length }) }}
              </el-tag>
              <span class="form-hint">{{ $t('nasub.upload.modelRangeEdit') }}</span>
            </div>
          </div>
        </div>

        <!-- 密钥在站点与方案之后（先定目标，再贴账号） -->
        <div class="mode-row">
          <span class="mode-label">{{ $t('nasub.upload.addMode') }}</span>
          <ChannelKeyInput
            v-model:content="keyRaw"
            v-model:mode="mode"
            v-model:multi-key-mode="multiKeyMode"
            :single-only="singleOnly"
            :vertex-json="vertexJsonMode"
            :key-hint="currentType.keyHintKey ? t(currentType.keyHintKey) : ''"
            :key-upload-accept="currentType.keyUploadAccept ?? ''"
            :single-line-single="singleOnly"
            @pick-mode="modeTouched = true"
          />
        </div>

        <div class="submit-row">
          <el-button :disabled="submitting" @click="resetForm">{{ $t('nasub.upload.reset') }}</el-button>
          <el-button type="primary" :loading="submitting" :disabled="!ready" @click="submit">
            {{ $t('nasub.upload.submit') }}
          </el-button>
        </div>
      </div>
    </div>

    <ModelRangeDialog
      v-model:visible="rangeVisible"
      v-model:selected="modelRange"
      :models="templateModels"
    />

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
import ChannelTargetPicker from '@/components/nasub/ChannelTargetPicker.vue'
import ChannelKeyInput from '@/components/nasub/ChannelKeyInput.vue'
import ModelRangeDialog from '@/components/nasub/ModelRangeDialog.vue'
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
 * 添加供货页（供应商工作台）：选择顺序 = 先选站点、再选方案（账号，
 * 按渠道类型分组），然后贴密钥。密钥模式自动识别，标签留空自动生成，
 * 提交后原地展示每个渠道的推送状态（结果卡轮询）。类型随方案（模板）
 * 派生，不需要单独回答。治理红线不变：没有地址输入（Azure 逐资源地址
 * 随密钥走）、模型只能选模板清单的子集、提交体由后端按模板合并基线。
 */
defineOptions({ name: 'NaSubPortalUpload' })

const router = useRouter()
const { t } = useI18n()

// ---- 可选方案与站点（各取一次，失败可重试） ----
const types = ref<ChannelTypeView[]>([])
const pools = ref<{ id: number; name: string; accept_new: boolean }[]>([])

async function loadOnce() {
  const [typesRes, poolsRes] = await Promise.all([listChannelTypes(), listPoolNames()])
  types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
  pools.value = ((poolsRes as unknown as { data: { id: number; name: string; accept_new: boolean }[] }).data) ?? []
}
void loadOnce()

function poolNameOf(poolId: number): string {
  return pools.value.find(p => p.id === poolId)?.name ?? `#${poolId}`
}

// ---- 选择状态：站点 → 方案（类型随方案派生） ----
const pickedPool = ref(0)
const poolTouched = ref(false)
const pickedTemplate = ref(0)
const providerModel = reactive<Record<string, unknown>>({})

const template = computed(() => types.value.find(tp => tp.template_id === pickedTemplate.value))
const templateModels = computed(() =>
  (template.value?.models || '').split(',').map(s => s.trim()).filter(Boolean))

const pickedType = computed(() => template.value?.type ?? 0)
const currentType = computed(() => channelTypeOf(pickedType.value))
const isVertex = computed(() => currentType.value.id === 41)
const vertexApiKeyMode = computed(() => isVertex.value && providerModel.vertexKeyType === 'api_key')
const vertexJsonMode = computed(() => isVertex.value && !vertexApiKeyMode.value)
const singleOnly = computed(() => vertexApiKeyMode.value)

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

// ---- 密钥与模式 ----
const keyRaw = ref('')
const mode = ref<UploadMode>('single')
const modeTouched = ref(false)
const multiKeyMode = ref('random')

// 粘贴内容变化时自动切模式；用户手动点选后（modeTouched）不再自动切
watch([keyRaw, vertexApiKeyMode, vertexJsonMode], () => {
  if (modeTouched.value) return
  mode.value = autoMode(keyRaw.value, { singleOnly: singleOnly.value, vertexJson: vertexJsonMode.value })
})

// ---- 模型范围 ----
const rangeVisible = ref(false)
const modelRange = ref<string[] | null>(null)

// ---- 换站点：已填内容先确认（取消则保持原状），确认后选定该站点下
//      默认方案并重置派生选择 ----
async function onPickPool(poolId: number) {
  const dirty = keyRaw.value.trim() !== '' || Object.keys(buildExtra(channelFields.value, providerModel) ?? {}).length > 0
  if (dirty) {
    try {
      await ElMessageBox.confirm(t('nasub.upload.poolChangeConfirm'), t('nasub.upload.poolChangeTitle'), { type: 'warning' })
    } catch {
      // 取消：pickedPool 由 v-model 未更新而保持
      return
    }
  }
  poolTouched.value = true
  pickedPool.value = poolId
  pickedTemplate.value = types.value.find(tp => tp.pool_id === poolId)?.template_id ?? 0
  resetDynamic()
}

/** 换站点后按 schema 重置动态字段与派生选择（标识保留）。 */
function resetDynamic() {
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  keyRaw.value = ''
  mode.value = 'single'
  modeTouched.value = false
  modelRange.value = null
}

watch(pickedTemplate, () => {
  // 换方案：类型/模型清单可能都变了，动态字段与模型范围按新方案重置
  // （已贴的密钥保留——站点不变时换账号常见）
  modelRange.value = null
  Object.assign(providerModel, blankProviderModel(channelFields.value))
})

function onFieldSet(key: string, value: unknown) {
  providerModel[key] = value
}

// ---- 提交 ----
const label = ref('')
const submitting = ref(false)

const keyOk = computed(() => {
  if (keyRaw.value.trim() === '') return false
  if (mode.value === 'single') return true
  const { count } = scanKeys(keyRaw.value)
  return count > 0 && count <= 50
})

const ready = computed(() =>
  pickedTemplate.value > 0 && keyOk.value &&
  providerFieldsReady(channelFields.value, providerModel))

const { proof, withProof, proofRun } = useProof('channel.save')

async function runSubmit(token: string) {
  submitting.value = true
  try {
    const extra = buildExtra(channelFields.value, providerModel)
    const payload = buildUploadPayload({
      templateId: pickedTemplate.value,
      label: label.value,
      key: keyRaw.value,
      mode: mode.value,
      multiKeyMode: multiKeyMode.value,
      // 全选口径不送 models（后端取模板全量）；子集送模板顺序的清单
      models: modelRange.value === null ? undefined : templateModels.value.filter(m => modelRange.value!.includes(m)).join(','),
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
  poolTouched.value = true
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
  modeTouched.value = false
  mode.value = 'single'
  modelRange.value = null
  Object.assign(providerModel, blankProviderModel(channelFields.value))
}

function goChannels() {
  void router.push({ path: '/portal/channels', query: result.label ? { keyword: result.label } : {}})
}

function resetForm() {
  keyRaw.value = ''
  label.value = ''
  modeTouched.value = false
  mode.value = 'single'
  multiKeyMode.value = 'random'
  modelRange.value = null
  Object.assign(providerModel, blankProviderModel(channelFields.value))
}
</script>

<style lang="scss" scoped>
.upload-page { max-width: 1080px; }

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

.two-col {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 24px;

  @media (max-width: 900px) {
    grid-template-columns: 1fr;
  }
}

.type-required { color: var(--el-color-danger); }

.label-item {
  margin-top: 16px;
  width: 100%;
}

.type-hint { margin-bottom: 12px; }

.provider-fields { margin-bottom: 12px; }

.range-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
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
