<template>
  <!-- 添加供货/上号（匹配口径）：表单顺序「先标识后选择」——批次名称
       （标识，必填）在最前，随后渠道分类 + 分组 + 模型（分组随分类自动
       带出）；提交后由后端只在所选分组的启用模板里按「请求模型 ∩ 模板
       模型」挑模板，每个交集非空的模板落一条渠道（配置存主表，渠道挂
       supply_id 作子表；渠道名按「标识-日期-时间-随机码」生成，渠道列表
       按批次名称查询）。Tab 双口径与 new-api 渠道创建对齐：批量上传（聚合）
       = 多密钥并成一把（multi_to_single，策略随机/轮询），单个上传 = 单密钥。
       供应商工作台（/portal/upload，复用 /nasub/admin/upload 的页面组件）
       与供货管理后台共用本面板；提交成功的弹窗只给确认按钮，要看进度去
       「我的渠道/渠道管理」页。 -->
  <div class="upload-page">
    <!-- 表单卡：提交成功不切页，表单保留（密钥就地清空） -->
    <div class="form-card">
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

      <!-- 补齐失败命中：批次行跳转而来（?retry=），配置沿用主表只贴密钥 -->
      <el-alert
        v-if="retryOfSupply > 0"
        :title="$t('nasub.upload.retryBanner', { label: retryLabel })"
        type="warning"
        :closable="false"
        class="retry-banner"
        show-icon
      />

      <!-- 左右分栏：左=批次名称（必填，先定批次）→ 渠道分类 → 分组 →
           模型（必选）→ 高级选项，右=随所选分类的配置（类型说明、类型
           附加字段、密钥） -->
      <div class="upload-grid">
        <div class="pane">
          <!-- 批次名称（标识，必填）：主表自己的名字，先定批次再选目标；
               命中的渠道按「标识-日期-时间-随机码」各自生成渠道名，渠道
               列表按批次名称查询 -->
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
              @clear="labelTouched = true"
            >
              <template #suffix><el-icon><PriceTag /></el-icon></template>
            </el-input>
            <div class="form-hint">{{ $t('nasub.upload.labelHint') }}</div>
          </el-form-item>

          <!-- 渠道分类：启用模板跨站点聚合出的类型卡片（该类型有启用模板才
               出现）；推送目标（站点/分组/地址）由后端按交集在这些模板里挑 -->
          <CategoryPicker
            v-if="types.length > 0"
            v-model:type-id="pickedType"
            :types="types"
          />
          <el-empty v-else-if="typesLoadFailed" :description="$t('nasub.upload.typeLoadFail')" :image-size="60">
            <el-button size="small" @click="loadOnce">{{ $t('common.refresh') }}</el-button>
          </el-empty>
          <div v-if="typeTouched && pickedType === 0" class="form-hint type-required">
            {{ $t('nasub.upload.typeRequired') }}
          </div>

          <!-- 渠道分组 = 方案胶囊（参考 tokenrio 上传页设计）：分类选完自动
               带出，单选一枚；分组是运营定的口径单元（结算折扣/模型范围），
               提交后只在该分组的启用模板里匹配。停用分组不进胶囊（目录行
               带 group_enabled，groupOptions 过滤；提交侧后端同口径拦截） -->
          <div v-if="pickedType > 0" class="scheme-block">
            <div class="scheme-label">
              {{ $t('nasub.upload.groupPicker') }}
              <span class="scheme-required">{{ $t('nasub.upload.requiredMark') }}</span>
            </div>
            <div
              v-if="groups.length > 0"
              class="scheme-row"
              :class="{ 'is-error': groupTouched && pickedGroup === 0 }"
            >
              <button
                v-for="g in groups"
                :key="g.id"
                type="button"
                class="scheme-chip"
                :class="{ 'is-active': g.id === pickedGroup }"
                @click="onPickGroup(g.id)"
              >{{ g.name }}</button>
            </div>
            <div v-else class="form-hint">{{ $t('nasub.upload.groupEmpty') }}</div>
            <div v-if="groupTouched && pickedGroup === 0" class="form-hint scheme-error-hint">
              {{ $t('nasub.upload.groupRequired') }}
            </div>
            <div v-else-if="groups.length > 0" class="form-hint">{{ $t('nasub.upload.groupHint') }}</div>
          </div>

          <!-- 模型（必选）：候选 = 所选分组启用模板模型的并集；提交后按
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
              :placeholder="pickedGroup === 0 ? $t('nasub.upload.modelsLockedPh') : $t('nasub.upload.modelsPh')"
              :disabled="pickedType === 0 || pickedGroup === 0"
              @update:model-value="modelsTouched = true"
            >
              <el-option v-for="m in candidateModels" :key="m" :label="m" :value="m" />
            </el-select>
            <div class="form-hint">{{ $t('nasub.upload.modelsHint') }}</div>
          </el-form-item>

          <!-- 高级选项：模型映射 + RPM 保护 + 出口代理（匹配口径代理只收
               共用一行——命中数由系统算出，没有可对应的行序）。内容包单一
               根容器：rolldown 会吞平铺的 form-item（同 ProviderFields） -->
          <el-collapse v-if="pickedType > 0" v-model="advancedOpen" class="advanced-collapse">
            <el-collapse-item name="advanced">
              <template #title>
                <span>{{ $t('nasub.upload.advanced') }}</span>
              </template>

              <div class="adv-stack">
                <el-form-item :label="$t('nasub.upload.modelMapping')" class="mm-item">
                  <!-- 键候选 = 所选分组的模型并集：可视化行是组合框，可按规则批量生成映射 -->
                  <CodeJsonEditor
                    v-model="modelMapping"
                    field="modelMapping"
                    mapping
                    :name="$t('nasub.upload.modelMapping')"
                    :example="MAPPING_EXAMPLE"
                    :key-options="candidateModels"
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

          <!-- 类型附加字段：schema 驱动，随密钥走（AWS 密钥类型 / Vertex
               区域…；Azure 的地址与版本编进三段式密钥，无表单字段）；
               模板基线由后端按命中模板合并，这里只填请求侧 -->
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
            <!-- 类型格式说明只在上方的类型提示框出现一次（typeHint），
                 密钥输入不再重复渲染同一段文案。AWS 的形态胶囊（Bedrock
                 密钥 / Claude 代理 api.aws）切换提示与校验口径 -->
            <div v-if="activeKeyMode" class="key-mode-pills">
              <button
                v-for="m in currentType.keyModes"
                :key="m.key"
                type="button"
                class="key-mode-pill"
                :class="{ 'is-active': m.key === activeKeyMode.key }"
                @click="keyMode = m.key"
              >{{ t(m.labelKey) }}</button>
            </div>
            <ChannelKeyInput
              v-if="activeTab === 'batch'"
              v-model:content="keyRaw"
              mode="multi_to_single"
              batch-only
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-placeholder="activeKeyMode?.placeholderMulti ?? currentType.keyPlaceholderMulti ?? ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="singleOnly"
              :hide-note="!!activeValidator"
            />
            <ChannelKeyInput
              v-else
              v-model:content="keyRaw"
              mode="single"
              hide-mode
              :single-only="singleOnly"
              :vertex-json="vertexJsonMode"
              :key-placeholder="activeKeyMode?.placeholderSingle ?? currentType.keyPlaceholderSingle ?? ''"
              :key-upload-accept="currentType.keyUploadAccept ?? ''"
              :single-line-single="singleOnly"
              :hide-note="!!activeValidator"
            />
            <!-- 类型声明了实时校验器（azure 三段式 / aws claude_proxy /
                 openai 计行）：统计行 + 首个坏行报错（openai 无格式项），
                 有坏行时提交闸门拦下 -->
            <template v-if="keyCheck">
              <div class="key-stats">
                <span class="key-stat-ok">{{ t('nasub.upload.azureOk', { n: keyCheck.ok }) }}</span>
                <span v-if="keyCheckHasFormat" :class="keyCheck.bad > 0 ? 'key-stat-bad' : ''">{{ t('nasub.upload.azureBad', { n: keyCheck.bad }) }}</span>
                <span class="key-stat-total">{{ t('nasub.upload.azureTotal', { n: keyCheck.total }) }}</span>
              </div>
              <p v-if="keyCheck.firstBad > 0" class="key-format-error">
                {{ keyErrorText }}
              </p>
            </template>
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

    <!-- 提交成功弹窗：不整页跳结果卡，表单保留、密钥已就地清空；只给主表
         信息（批次名称 + 命中/失败数量），不展示子表渠道明细（渠道名称/
         推送状态不下发给用户）；明细与运维入口在管理端「渠道管理」页。
         推送在请求内同步完成，没有「后台推送中」；replayed 是重复提交的
         回放（原批次原样带回），单独说明 -->
    <el-dialog
      v-model="result.visible"
      :title="result.replayed ? $t('nasub.upload.replayTitle') : $t('nasub.upload.resultTitle', { count: okCount })"
      width="460px"
      top="6vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <template v-if="result.replayed">
        <div class="result-batch">
          {{ $t('nasub.upload.replayBody', { label: result.label, count: result.replayedCount }) }}
        </div>
        <div class="result-batch">{{ $t('nasub.upload.replayHint') }}</div>
      </template>
      <template v-else>
        <div class="result-batch">
          {{ $t('nasub.upload.resultBatch', { label: result.label }) }}
          <template v-if="failedCount > 0">
            · {{ $t('nasub.upload.resultFailed', { failed: failedCount }) }}
          </template>
        </div>
        <!-- 失败命中逐条列出：模板名 + 拒绝原因（站点停收/失联/定型失败） -->
        <div v-if="failedCount > 0" class="result-failed">
          <div class="result-failed-title">{{ $t('nasub.upload.resultFailedList', { failed: failedCount }) }}</div>
          <div v-for="m in failedMatches" :key="`${m.template_id}-${m.pool_id}`" class="result-failed-row">
            <span class="result-failed-name">{{ m.template_name || `#${m.template_id}` }}</span>
            <span class="result-failed-msg">{{ m.msg }}</span>
          </div>
        </div>
        <div class="result-batch">{{ $t('nasub.upload.resultMainOnly') }}</div>
        <div class="result-batch">{{ $t('nasub.upload.resultKeyCleared') }}</div>
      </template>

      <template #footer>
        <el-button type="primary" @click="result.visible = false">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PriceTag } from '@element-plus/icons-vue'

import CategoryPicker from '@/components/nasub/CategoryPicker.vue'
import ChannelKeyInput from '@/components/nasub/ChannelKeyInput.vue'
import CodeJsonEditor from '@/components/nasub/CodeJsonEditor.vue'
import ProviderFields from '@/components/nasub/ProviderFields.vue'
import {
  awsClaudeProxyStats, azureKeyStats, buildMatchPayload, groupOptions, modelsOfGroup, openaiKeyStats, scanKeys, vertexJsonBadAt
} from '@/constants/channelKeyMode'
import {
  blankProviderModel, buildExtra, channelTypeOf, providerFieldsReady, providerJsonFields
} from '@/constants/nasubChannelTypes'
import { guardJsonFields, type JsonFieldRef } from '@/composables/jsonFieldGuard'
import { MAPPING_EXAMPLE } from '@/constants/jsonField'
import {
  addChannel, listChannelTypes,
  type ChannelMatchOutcome, type ChannelTypeView
} from '@/api/nasub'

/**
 * 添加供货/上号共享面板（匹配口径）：Tab 双口径与 new-api 渠道创建对齐——
 * 批量上传（聚合）= 多密钥并成一把（multi_to_single，随机/轮询策略），单个
 * 上传 = 一把密钥（single）。目标选择只剩渠道分类（启用模板跨站点聚合的
 * 类型卡片）+ 模型多选（该分类启用模板模型的并集）；提交后由后端按「请求
 * 模型 ∩ 启用模板模型」挑模板，每个交集非空的模板落一条渠道：配置存主表
 * （nasub_supply），渠道挂 supply_id 作子表，回执走成功弹窗。治理红线
 * 不变：没有地址输入（Azure 的地址与版本编进三段式密钥 资源段|密钥|API版本）、
 * 模型只能选启用模板清单里出现过的名字、提交体由后端按命中模板合并基线。
 *
 * 两侧入口共用同一份页面（工作台 /portal/upload 直接复用 /nasub/admin/upload
 * 的页面组件）：提交成功的弹窗只给一个确认按钮，收下回执继续下一批；
 * 查进度走侧边菜单的「我的渠道/渠道管理」页。
 */
const { t } = useI18n()

// ---- 可选方案（各取一次，失败可重试）----
const types = ref<ChannelTypeView[]>([])
// 首屏加载失败的可见兜底：本页是供应商的主入口，keep-alive 下组件不销毁，
// 一次瞬时失败曾让分类选择器整场空白且无任何重试入口。
const typesLoadFailed = ref(false)

async function loadOnce() {
  typesLoadFailed.value = false
  try {
    const typesRes = await listChannelTypes()
    types.value = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
  } catch {
    typesLoadFailed.value = true
  }
}
void loadOnce().then(() => applyRetryPrefill())

// ---- 补齐失败命中（?retry=<批次id>&type&group&label&models）：失联渠道页
// 的批次行跳转过来——配置沿用批次主表（服务端以主表为准，retry_of_supply
// 挂回原批次不新建行），这里只预填定位字段方便核对；密钥必须重新粘贴。
const route = useRoute()
const retryOfSupply = ref(Number(route.query.retry ?? 0) || 0)
const retryLabel = String(route.query.label ?? '')

async function applyRetryPrefill() {
  if (!retryOfSupply.value) return
  let tries = 0
  while (types.value.length === 0 && tries < 50) {
    await new Promise(r => setTimeout(r, 100))
    tries++
  }
  const type = Number(route.query.type ?? 0)
  const group = Number(route.query.group ?? 0)
  if (type && types.value.some(x => x.type === type)) {
    pickedType.value = type
    await nextTick()
    if (group && groups.value.some(g => g.id === group)) {
      pickedGroup.value = group
      await nextTick()
    }
    const models = String(route.query.models ?? '').split(',').filter(Boolean)
    if (models.length) pickedModels.value = models
  }
}

// ---- Tab 与目标选择：分类必选、分组必选（随分类带出）、模型必选，模板由
// 后端在所选分组的启用模板里按交集挑 ----
const activeTab = ref<'batch' | 'single'>('single')
const pickedType = ref(0)
const typeTouched = ref(false)
const pickedGroup = ref(0)
const groupTouched = ref(false)
const pickedModels = ref<string[]>([])
const modelsTouched = ref(false)
const providerModel = reactive<Record<string, unknown>>({})

/** Vertex 上号预填的部署地区默认（对齐 tokenrio）：默认 global + 常用模型
 *  专用区域，供应商可改；清空 = 未设置（提交时模板基线补底）。 */
const VERTEX_REGION_PREFILL = JSON.stringify({
  default: 'global',
  'gemini-1.5-pro-002': 'europe-west2',
  'gemini-1.5-flash-002': 'europe-west2',
  'claude-3-5-sonnet-20240620': 'europe-west1'
})

/** 模式由 Tab 决定：批量 = 多密钥聚合（multi_to_single），单个 = single。
 *  聚合密钥的分流策略不再暴露选择：固定 random 随请求下发（multi_key_mode）。 */
const mode = computed(() => (activeTab.value === 'batch' ? 'multi_to_single' : 'single'))

/** 所选分类下挂启用模板的分组（随分类自动带出）——级联第二级。 */
const groups = computed(() => groupOptions(types.value, pickedType.value))

/** 所选分组启用模板的模型并集（去重保序）——模型多选的候选源。 */
const candidateModels = computed(() => modelsOfGroup(types.value, pickedType.value, pickedGroup.value))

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

const typeHint = computed(() => {
  const hintKey = activeKeyMode.value?.hintKey ?? currentType.value.keyHintKey
  return hintKey ? t(hintKey) : ''
})

// ---- 密钥（无模式切换：模式由 Tab 决定） ----
const keyRaw = ref('')

/** AWS 的密钥形态（配置区胶囊二选一）：所选形态决定提示/占位/校验；未选
 *  或类型没有 keyModes 时回退类型顶层字段（OpenAI/Gemini 等单形态类型）。 */
const keyMode = ref('')
const activeKeyMode = computed(() => {
  const modes = currentType.value.keyModes
  if (!modes?.length) return undefined
  return modes.find(m => m.key === keyMode.value) ?? modes[0]
})
const activeValidator = computed<'azure' | 'openai' | 'awsClaudeProxy' | undefined>(() =>
  activeKeyMode.value?.validator ?? currentType.value.keyValidator)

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

const keyOk = computed(() => keyCount.value > 0 && (activeTab.value === 'batch' ? keyCount.value <= 50 : true) &&
  // 类型声明了实时校验器（azure 三段式 / openai 计行）：有格式错误才拦
  (!keyCheck.value || keyCheck.value.bad === 0))

/** 类型声明的逐行校验统计（可上传/格式错误/共几行 + 首个坏行号）：azure
 *  三段式验形状、aws claude_proxy 验 密钥,BaseURL+白名单（口径同后端
 *  parseAzureKey / parseAwsClaudeProxyKey），openai 只数行不限格式。密钥
 *  框下方实时展示；聚合一致性仍由后端把关。 */
const keyCheck = computed(() => {
  const v = activeValidator.value
  if (!v || keyCount.value === 0) return null
  return v === 'azure' ? azureKeyStats(keyRaw.value)
    : v === 'awsClaudeProxy' ? awsClaudeProxyStats(keyRaw.value)
      : openaiKeyStats(keyRaw.value)
})

/** 首个坏行的报错文案：AWS claude_proxy 区分「缺 BaseURL」与「不在白名单」，
 *  其余类型（azure 三段式）用统一句式。 */
const keyErrorText = computed(() => {
  const kc = keyCheck.value
  if (!kc || kc.firstBad === 0) return ''
  if (activeValidator.value === 'awsClaudeProxy') {
    return t(kc.firstBadKind === 'whitelist' ? 'nasub.upload.awsBadLineWhitelist' : 'nasub.upload.awsBadLineShape', { n: kc.firstBad })
  }
  return t('nasub.upload.azureBadLine', { n: kc.firstBad })
})

/** 统计行是否带「格式错误」项：openai 只数行没有格式概念。 */
const keyCheckHasFormat = computed(() => activeValidator.value !== 'openai')

// ---- 模型映射 / 出口代理 / RPM 保护 ----
const modelMapping = ref('')
/** 高级选项折叠面板展开的项：默认收起；保存被拦时由闸门展开（模型映射住在里面）。 */
const advancedOpen = ref<string[]>([])
const rpmEnabled = ref(false)
const rpmLimit = ref(1000)
const rpmRamp = ref(5)
const proxyRaw = ref('')

/** 映射编辑器的按钮组：没有模板基线可选（基线由后端按命中模板合并），
 *  「填入示例」恒在——给一个可改的样例。 */
const mmDefaults = computed(() => [
  { label: t('nasub.upload.fillExample'), value: '{"gpt-4o":"gpt-4o-2024-08-06"}' }
])

/** 代理示例（socks5 口径）：「填入示例」按钮带入，可改可清空。写公网地址——
 *  服务端拒收内网/回环代理（出口代理由站点去拨），127.0.0.1 填了也提交不了。 */
const PROXY_EXAMPLE = 'socks5://user:pass@proxy.example.com:1080'
const fillProxyExample = () => { proxyRaw.value = PROXY_EXAMPLE }

const proxyLines = computed(() =>
  proxyRaw.value.split(/\r?\n/).map(s => s.trim()).filter(Boolean))

function onFieldSet(key: string, value: unknown) {
  providerModel[key] = value
}

/** 换分类后重置分组、模型，并按 schema 重置动态字段与映射（批次名称保留）。
 *  Vertex 选中即预填部署地区默认值（默认 global + 常用模型专用区域，
 *  对齐 tokenrio Vertex AI · Gemini 分组）。 */
watch(pickedType, () => {
  typeTouched.value = true
  pickedGroup.value = 0
  groupTouched.value = false
  pickedModels.value = []
  modelsTouched.value = false
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  if (pickedType.value === 41 && !String(providerModel.other ?? '').trim()) {
    providerModel.other = VERTEX_REGION_PREFILL
  }
  keyRaw.value = ''
  modelMapping.value = ''
  resetRelay()
})

/** 换分组重置模型选择：模型候选随分组收窄，跨组沿用没有意义。 */
watch(pickedGroup, () => {
  pickedModels.value = []
  modelsTouched.value = false
})

/** 点方案胶囊：选中即标 touched（就地表单校验），模型清空交给上面的 watch。 */
function onPickGroup(id: number) {
  groupTouched.value = true
  pickedGroup.value = id
}

/** RPM 回到默认（关闭保护、上限 1000、爬坡 5 分钟）；代理从零填写。 */
function resetRelay() {
  rpmEnabled.value = false
  rpmLimit.value = 1000
  rpmRamp.value = 5
  proxyRaw.value = ''
}

// ---- 提交 ----
const label = ref('')
const labelTouched = ref(false)
const submitting = ref(false)

const modelsOk = computed(() => pickedModels.value.length > 0)
/** 批次名称必填：主表的名字，渠道按它命名、渠道列表按它查询。补齐模式
 *  （retry_of_supply）例外：不重述标识也行，服务端回落批次主表名。 */
const labelOk = computed(() => retryOfSupply.value > 0 || label.value.trim().length > 0)

const ready = computed(() =>
  pickedType.value > 0 && pickedGroup.value > 0 && modelsOk.value && labelOk.value && keyOk.value &&
  providerFieldsReady(channelFields.value, providerModel))

async function runSubmit() {
  submitting.value = true
  try {
    // 类型附加配置 + 高级选项的模型映射（模板基线由服务端按命中模板补缺）
    const extra = { ...(buildExtra(channelFields.value, providerModel) ?? {}) }
    const mm = modelMapping.value.trim()
    if (mm) extra.model_mapping = mm
    const payload = buildMatchPayload({
      type: pickedType.value,
      groupId: pickedGroup.value,
      label: label.value,
      key: keyRaw.value,
      mode: mode.value,
      // 聚合密钥的分流策略固定随机（UI 不再暴露）；AWS 随形态胶囊下发
      // key_mode（bedrock / claude_proxy），其余类型空串不携带
      multiKeyMode: 'random',
      models: pickedModels.value,
      proxy: proxyRaw.value,
      key_mode: activeKeyMode.value?.key ?? '',
      rpm_limit: rpmEnabled.value ? rpmLimit.value : 0,
      rpm_ramp_minutes: rpmEnabled.value ? rpmRamp.value : 0,
      extra
    })
    // 提交幂等键：同一次填写的重复提交（双击/网络重试）带着同一个键，服务端
    // 命中即返回原批次，不再建出第二份渠道。成功后换新键（见 runSubmit）。
    payload.request_id = requestId.value
    if (retryOfSupply.value > 0) payload.retry_of_supply = retryOfSupply.value
    const res = await addChannel(payload)
    const data = res.data ?? {}
    // 提交成功（含幂等回放）即换新的幂等键：表单保留着、下一批密钥接着贴，
    // 沿用旧键会被服务端当成上一次的重试整批回放——第二批密钥一个都推不
    // 出去，弹窗却报「已提交 0 个渠道」。网络失败不动键：重试仍靠它去重。
    requestId.value = nextRequestId()
    startResult(data.matches ?? [], data.label ?? label.value.trim(), data)
  } finally {
    submitting.value = false
  }
}

async function submit() {
  typeTouched.value = true
  groupTouched.value = true
  modelsTouched.value = true
  labelTouched.value = true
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
  // JSON 字段的闸门：编辑器是所见即所存的，写坏的文本就留在表单里——提交
  // 这一步逐个校验，有一处不合法就拦下并带到它面前，不拿坏值去请求
  if (!await guardJsonFields(jsonFields())) return
  void runSubmit()
}

/** 本页的 JSON 字段：模型映射（住在折叠面板里）+ 类型附加里的 JSON 字段
 *  （Vertex 部署区域）。映射被拦时先展开高级选项，闸门才量得到它的位置。 */
function jsonFields(): JsonFieldRef[] {
  return [
    {
      field: 'modelMapping', value: modelMapping.value, name: t('nasub.upload.modelMapping'),
      example: MAPPING_EXAMPLE, mapping: true,
      reveal: () => { advancedOpen.value = ['advanced'] }
    },
    ...providerJsonFields(channelFields.value, providerModel, key => t(key))
  ]
}

// ---- 结果弹窗：提交成功不整页切换，表单保留、密钥就地清空，可继续贴
// 下一批密钥；其余选择（分类/分组/模型/批次名称）不动 ----
const result = reactive({
  visible: false, label: '',
  matches: [] as ChannelMatchOutcome[],
  // replayed：服务端判定本次是重复提交（同 request_id 的重试），没有新建
  // 渠道，带回的是原批次的渠道数——如实说明，不报成「提交了 0 个」。
  replayed: false, replayedCount: 0
})

const okCount = computed(() => result.matches.filter(m => m.ok).length)
const failedCount = computed(() => result.matches.filter(m => !m.ok).length)
// 失败命中逐条列出：模板名 + 原因（站点停收/失联等拒绝文案在此可见）——
// 只显示数量会让「该模板的站点已停止接收新渠道」这类原因被吞掉。
const failedMatches = computed(() => result.matches.filter(m => !m.ok))

function startResult(
  matches: ChannelMatchOutcome[], label: string,
  meta: { replayed?: boolean; ids?: number[] } = {}
) {
  result.visible = true
  result.matches = matches
  result.label = label
  result.replayed = meta.replayed === true
  result.replayedCount = meta.ids?.length ?? 0
  // 弹窗提示的同时清空密钥输入（换 Tab / 换分类的清空口径一致）
  keyRaw.value = ''
}

// ---- 结果弹窗与重置 ----
function resetForm() {
  keyRaw.value = ''
  label.value = ''
  modelMapping.value = ''
  resetRelay()
  Object.assign(providerModel, blankProviderModel(channelFields.value))
  if (pickedType.value === 41 && !String(providerModel.other ?? '').trim()) {
    providerModel.other = VERTEX_REGION_PREFILL
  }
  requestId.value = nextRequestId()
}

// 提交幂等键：一次提交一个键——表单重置换新，提交成功后也换新（下一次
// 提交是新的批次）；只有没拿到成功响应的重试才沿用旧键。crypto.randomUUID
// 现代浏览器全支持；退化用时间戳+随机。
function nextRequestId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `req-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}
const requestId = ref(nextRequestId())
</script>

<style lang="scss" scoped>
.upload-page { max-width: 1180px; }

.form-card {
  padding: 20px 24px;
  background: var(--el-bg-color);
  border-radius: var(--ga-radius);
  border: 1px solid var(--el-border-color-lighter);
}

.page-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  margin-bottom: 12px;
}

// 页头字号全站归一（ChannelsPanel 原也是 18px）：表单页标题与列表页同级
.page-title {
  margin: 0;
  font-size: 18px;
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
  // 类型说明（Azure 三段式三条款）按 \n 分行、超宽自动折行
  white-space: pre-line;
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

.retry-banner {
  margin-bottom: 14px;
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

// 方案胶囊（渠道分组，参考 tokenrio 上传页设计）：分类卡片下方一行圆角
// 胶囊按钮，选中 = 主色填充反白；分组必选，未选时提交前就地报错。
// 上下留足间距，与分类卡片提示、模型字段之间拉开呼吸感
.scheme-block {
  margin-top: 36px;
  margin-bottom: 18px;
}

.scheme-label {
  margin-bottom: 12px;
  font-weight: 600;
  font-size: 13px;
  color: var(--el-text-color-primary);
}

.scheme-required {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-weight: 400;
  font-size: 12px;
}

.scheme-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 6px;
}

.scheme-block .form-hint { margin-top: 10px; }

.scheme-chip {
  padding: 7px 18px;
  border: 1px solid var(--el-border-color);
  border-radius: 999px;
  background: var(--el-bg-color);
  color: var(--el-text-color-regular);
  font-size: 13px;
  line-height: 1.4;
  cursor: pointer;
  transition: border-color 0.2s, background 0.2s, color 0.2s, box-shadow 0.2s;

  &:hover {
    border-color: var(--el-color-primary-light-5);
    color: var(--el-color-primary);
  }

  &.is-active {
    background: var(--el-color-primary);
    border-color: var(--el-color-primary);
    color: var(--ga-text-inverse);
    font-weight: 600;
    box-shadow: var(--ga-shadow);
  }
}

.scheme-row.is-error .scheme-chip:not(.is-active) {
  border-color: var(--el-color-danger-light-5);
}

.scheme-error-hint { color: var(--el-color-danger); }

.models-item {
  margin-top: 16px;
  width: 100%;
}

// 批次名称是表单第一个字段（先定批次再选目标），与下方分类卡片拉开间距
.label-item {
  margin-top: 0;
  margin-bottom: 18px;
  width: 100%;
}

.type-hint { margin-bottom: 12px; }

// AWS 的形态胶囊（Bedrock 密钥 / Claude 代理 api.aws）：选中实心主色白字
.key-mode-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
}

.key-mode-pill {
  padding: 6px 16px;
  border: 1px solid var(--el-border-color);
  border-radius: 999px;
  background: var(--el-bg-color);
  color: var(--el-text-color-regular);
  font-size: 13px;
  cursor: pointer;
  transition: border-color 0.2s, background 0.2s, color 0.2s;

  &:hover { border-color: var(--el-color-primary-light-5); }

  &.is-active {
    border-color: var(--el-color-primary);
    background: var(--el-color-primary);
    color: #fff;
  }
}

// Azure 三段式逐行校验：统计行（可上传/格式错误/共几行）与首个坏行报错
.key-stats {
  display: flex;
  gap: 10px;
  margin-top: 6px;
  font-size: 12px;

  .key-stat-ok { color: var(--el-color-success); }
  .key-stat-bad { color: var(--el-color-danger); }
  .key-stat-total { color: var(--el-text-color-secondary); }
}

.key-format-error {
  margin: 4px 0 0;
  color: var(--el-color-danger);
  font-size: 12px;
  line-height: 1.4;
}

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

// 结果弹窗内容行
.result-batch {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  line-height: 1.6;
}

// 失败命中列表：逐条模板 + 原因，超出弹窗高度就内滚
.result-failed {
  margin-top: 10px;
  max-height: 180px;
  overflow: auto;
  padding: 8px 10px;
  background: var(--ga-bg-subtle);
  border-radius: var(--ga-radius);

  .result-failed-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--el-color-danger);
    margin-bottom: 4px;
  }

  .result-failed-row {
    display: flex;
    gap: 8px;
    font-size: 12px;
    line-height: 1.7;
    align-items: baseline;
  }

  .result-failed-name {
    color: var(--el-text-color-primary);
    flex-shrink: 0;
  }

  .result-failed-msg {
    color: var(--el-text-color-secondary);
    word-break: break-all;
  }
}

.muted { color: var(--el-text-color-secondary); }
</style>
