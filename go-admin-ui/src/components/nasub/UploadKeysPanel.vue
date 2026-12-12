<template>
  <div class="upload-keys-panel">

    <!-- 一屏布局：双栏平铺（左 = 渠道配置 + 高级选项，右 = 密钥配置 +
         部署地区），高级选项永远直显（不折叠）；提交行钉在表单底部，
         整页不出现滚动条（高度按视口扣除页头计算）。单个 / 批量的口径
         切换收进密钥栏头部的分段控件——它改变的是密钥框的拆分口径 -->
    <el-form label-position="top" class="keys-form" @submit.prevent>
      <div class="upload-grid">
        <section class="pane pane-config" data-build="v2-proxy">
          <h3 class="pane-heading">{{ $t('nasub.uploadKeys.channelConfig') }}</h3>
          <el-form-item :label="$t('nasub.uploadKeys.category')" required>
            <div v-if="loadingTypes" class="muted">{{ $t('common.loading') }}</div>
            <div v-else-if="types.length === 0" class="muted">{{ $t('nasub.uploadKeys.categoryEmpty') }}</div>
            <el-select-v2
              v-else
              ref="categorySelect"
              v-model="picked"
              :options="categoryOptions"
              class="category-select"
              :aria-label="$t('nasub.uploadKeys.category')"
              :placeholder="$t('nasub.uploadKeys.categoryNeed')"
              filterable
            />
          </el-form-item>

          <template v-if="selectedType">
            <!-- 标签：留空自动生成（推送规则的上游分组是运营概念，后台自动处理，
           供应商不选；空 = 全部接收分组） -->
            <el-form-item :label="$t('nasub.uploadKeys.label')">
              <el-input
                v-model="label"
                clearable
                :maxlength="40"
                :placeholder="$t('nasub.uploadKeys.labelPh')"
                class="label-input"
              />
              <div class="form-hint">{{ $t('nasub.uploadKeys.labelHint') }}</div>
            </el-form-item>

            <!-- 高级选项：直接展开的分区标题（非折叠），模型范围 / 速率
                 保护两件都在光天化日之下 -->
            <div class="advanced-divider" :aria-label="$t('nasub.uploadKeys.advanced')">
              <span>{{ $t('nasub.uploadKeys.advanced') }}</span>
            </div>

            <el-form-item :label="$t('nasub.uploadKeys.models')" required>
              <el-select-v2
                :key="picked"
                ref="modelSelect"
                v-model="selectedModels"
                :options="modelOptions"
                class="models-select"
                :aria-label="$t('nasub.uploadKeys.models')"
                :placeholder="$t('nasub.uploadKeys.modelsNone')"
                multiple
                filterable
                clearable
              />
              <div class="form-hint">{{ $t('nasub.uploadKeys.modelsHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('nasub.uploadKeys.rate')">
              <!-- 速率保护：RPM / TPM 两个并排下拉（不限 = 不限制，tpm/rpm
                   0 上送；档位即原快捷值） -->
              <div class="rate-fields">
                <div class="rate-field">
                  <span class="rate-name">RPM</span>
                  <el-select ref="rpmSelect" v-model="rpm" class="rate-select">
                    <el-option :label="$t('nasub.uploadKeys.rateUnlimited')" :value="0" />
                    <el-option v-for="v in RPM_QUICK_VALUES" :key="v" :label="v.toLocaleString()" :value="v" />
                  </el-select>
                </div>
                <div class="rate-field">
                  <span class="rate-name">TPM</span>
                  <el-select ref="tpmSelect" v-model="tpm" class="rate-select">
                    <el-option :label="$t('nasub.uploadKeys.rateUnlimited')" :value="0" />
                    <el-option v-for="v in TPM_QUICK_VALUES" :key="v" :label="v.toLocaleString()" :value="v" />
                  </el-select>
                </div>
              </div>
              <div class="form-hint">{{ $t('nasub.uploadKeys.rateHint') }}</div>
            </el-form-item>
          </template>
        </section>

        <section v-if="selectedType" class="pane pane-key">
          <div class="pane-heading-row">
            <h3 class="pane-heading">{{ $t('nasub.uploadKeys.keyConfig') }}</h3>
            <!-- 单个 / 批量：密钥拆分口径的分段控件（原顶部 Tab 收编于此） -->
            <el-radio-group v-model="activeTab" size="small" class="mode-toggle">
              <el-radio-button value="single">{{ $t('nasub.uploadKeys.tabSingle') }}</el-radio-button>
              <el-radio-button value="batch">{{ $t('nasub.uploadKeys.tabBatch') }}</el-radio-button>
            </el-radio-group>
          </div>

          <!-- 密钥：所选分类的上传模板（格式说明 alert + 专属占位 + 逐行校验）；
           Vertex 分类换双格式口径——密钥格式（服务账号 JSON / API Key）×
           录入方式（上传文件 / 粘贴文本），上传文件支持拖拽多选，只在本地
           读取压行 -->
          <el-form-item :label="$t('nasub.uploadKeys.key')">
            <template v-if="isVertex">
              <div class="key-format-row">
                <span class="key-format-label">{{ $t('nasub.uploadKeys.keyFormat') }}</span>
                <el-radio-group v-model="keyFormat" size="small">
                  <el-radio-button value="json">{{ $t('nasub.uploadKeys.keyFormatJson') }}</el-radio-button>
                  <el-radio-button value="apikey">{{ $t('nasub.uploadKeys.keyFormatApikey') }}</el-radio-button>
                </el-radio-group>
                <span class="key-format-label">{{ $t('nasub.uploadKeys.inputMode') }}</span>
                <el-radio-group v-model="inputMode" size="small">
                  <el-radio-button value="file">{{ $t('nasub.uploadKeys.inputModeFile') }}</el-radio-button>
                  <el-radio-button value="paste">{{ $t('nasub.uploadKeys.inputModePaste') }}</el-radio-button>
                </el-radio-group>
              </div>
              <el-alert v-if="typeHint" type="info" :closable="false" class="template-alert">
                <div class="alert-body">{{ keyFormat === 'json' ? typeHint : vertexApikeyHint }}</div>
              </el-alert>
              <div
                v-if="inputMode === 'file'"
                class="key-upload-zone dropzone"
                @click="vertexFileInput?.click()"
                @dragover.prevent
                @drop.prevent="onVertexDrop"
              >
                <el-icon><UploadFilled /></el-icon>
                <span class="drop-title">{{ $t('nasub.uploadKeys.dropzoneTitle') }}</span>
                <div class="form-hint drop-hint">{{ $t('nasub.uploadKeys.dropzoneHint', { n: SERVICE_ACCOUNT_MAX_FILES }) }}</div>
                <div v-if="saCount > 0" class="sa-picked">
                  <span>{{ $t('nasub.uploadKeys.filesPicked', { n: saCount }) }}</span>
                  <el-button link type="danger" @click.stop="clearVertexFiles">{{ $t('nasub.uploadKeys.filesClear') }}</el-button>
                </div>
              </div>
              <el-input v-else v-model="keyRaw" type="textarea" :autosize="{ minRows: 4, maxRows: 8 }" :placeholder="keyPlaceholder" />
              <input ref="vertexFileInput" type="file" accept=".json,application/json" hidden multiple @change="onVertexFiles">
              <div class="form-hint key-hint">
                <template v-if="vertexFileBad">
                  <span class="hint-danger">{{ vertexFileBad }}</span>
                </template>
                <template v-else-if="singleMultiBad">
                  <span class="hint-danger">{{ $t('nasub.uploadKeys.singleMulti') }}</span>
                </template>
                <template v-else-if="activeTab === 'batch' && effectiveKeyCount > 0">
                  {{ $t('nasub.uploadKeys.countNote', { count: effectiveKeyCount, total: effectiveKeyCount }) }}
                  <span v-if="scan.keys.length > UPLOAD_KEY_LINES_MAX" class="hint-danger">
                    · {{ $t('nasub.uploadKeys.linesMax') }}
                  </span>
                </template>
                <template v-else>{{ $t('nasub.uploadKeys.keyHint') }}</template>
              </div>
            </template>
            <template v-else>
              <!-- AWS 统一分类：AK/SK、Bedrock API Key、带 Base URL；
                   带地址的形式支持同行内联或分开填写。 -->
              <div v-if="isAwsb || isAwsbProxy" class="key-format-row">
                <span class="key-format-label">
                  {{ $t('nasub.uploadKeys.keyFormat') }}
                </span>
                <el-radio-group v-if="isAwsb" v-model="awsbFormat" size="small">
                  <el-radio-button value="aksk">{{ $t('nasub.uploadKeys.awsbAksk') }}</el-radio-button>
                  <el-radio-button value="absk">{{ $t('nasub.uploadKeys.awsbAbsk') }}</el-radio-button>
                  <el-radio-button value="baseurl">{{ $t('nasub.uploadKeys.awsbBaseUrl') }}</el-radio-button>
                </el-radio-group>
                <el-radio-group v-if="isAwsbProxy" v-model="proxyInput" size="small">
                  <el-radio-button value="inline">{{ $t('nasub.uploadKeys.proxyInline') }}</el-radio-button>
                  <el-radio-button value="split">{{ $t('nasub.uploadKeys.proxySplit') }}</el-radio-button>
                </el-radio-group>
              </div>
              <el-alert v-if="typeHint" type="info" :closable="false" class="template-alert">
                <div class="alert-body">{{ typeHint }}</div>
              </el-alert>
              <!-- 代理分开填写：API Key 与 Base URL 两栏，提交时拼回同行内联 -->
              <div v-if="isAwsbProxy && proxyInput === 'split'" class="proxy-split">
                <div class="proxy-field">
                  <span class="proxy-label">{{ $t('nasub.uploadKeys.proxyKeyLabel') }}</span>
                  <el-input v-model="proxyKey" :placeholder="$t('nasub.uploadKeys.proxyKeyPh')" show-password />
                </div>
                <div class="proxy-field">
                  <span class="proxy-label">{{ $t('nasub.uploadKeys.proxyUrlLabel') }}</span>
                  <el-input v-model="proxyUrl" :placeholder="$t('nasub.uploadKeys.proxyUrlPh')" />
                  <div v-if="proxyKey !== '' && proxyUrl !== '' && !proxySplitOk" class="form-hint">
                    <span class="hint-danger">{{ $t('nasub.uploadKeys.proxyUrlBad') }}</span>
                  </div>
                </div>
              </div>
              <el-input v-else v-model="keyRaw" type="textarea" :autosize="{ minRows: 4, maxRows: 8 }" :placeholder="keyPlaceholder" />
              <div class="form-hint key-hint">
                <template v-if="singleMultiBad">
                  <span class="hint-danger">{{ $t('nasub.uploadKeys.singleMulti') }}</span>
                </template>
                <template v-else-if="proxyCheck.bad > 0">
                  <span class="hint-danger">{{ $t('nasub.uploadKeys.proxyLineBad', { n: proxyCheck.firstBad }) }}</span>
                </template>
                <template v-else-if="segCheck.bad > 0 && activeSegments === 1">
                  <span class="hint-danger">{{ $t('nasub.uploadKeys.abskBad', { n: segCheck.firstBad }) }}</span>
                </template>
                <template v-else-if="segCheck.bad > 0">
                  <span class="hint-danger">{{ $t('nasub.uploadKeys.segmentBad', { n: segCheck.firstBad, segs: activeSegments }) }}</span>
                </template>
                <template v-else-if="activeTab === 'batch' && scan.count > 0">
                  {{ $t('nasub.uploadKeys.countNote', { count: scan.keys.length, total: scan.count }) }}
                  <span v-if="scan.deduped > 0">· {{ $t('nasub.uploadKeys.dedupNote', { n: scan.deduped }) }}</span>
                  <span v-if="scan.keys.length > UPLOAD_KEY_LINES_MAX" class="hint-danger">
                    · {{ $t('nasub.uploadKeys.linesMax') }}
                  </span>
                </template>
                <template v-else>{{ $t('nasub.uploadKeys.keyHint') }}</template>
              </div>
            </template>
          </el-form-item>

          <!-- 部署地区（仅 Vertex 分类）：默认区域下拉（默认 global）+ 模型
               专用区域行，冻结随渠道 other 下发（站点侧按模型解析专用区域，
               其余走默认区域）；下拉可筛选、可自建区域名 -->
          <el-form-item v-if="isVertex" :label="$t('nasub.uploadKeys.region')">
            <div class="region-edit">
              <div class="region-default-row">
                <span class="region-label">{{ $t('nasub.uploadKeys.regionDefault') }}</span>
                <el-select
                  v-model="regionDefault"
                  class="region-select"
                  filterable
                  allow-create
                  default-first-option
                >
                  <el-option v-for="r in VERTEX_REGION_OPTIONS" :key="r" :label="r" :value="r" />
                </el-select>
              </div>
              <div class="region-rows-label">{{ $t('nasub.uploadKeys.regionRowsTitle') }}</div>
              <div v-for="(_, i) in regionRows" :key="i" class="region-row">
                <el-input v-model="regionRows[i].model" :placeholder="$t('nasub.uploadKeys.regionRowModelPh')" />
                <el-select
                  v-model="regionRows[i].region"
                  class="region-row-select"
                  :placeholder="$t('nasub.uploadKeys.regionRowRegionPh')"
                  filterable
                  allow-create
                  default-first-option
                >
                  <el-option v-for="r in VERTEX_REGION_OPTIONS" :key="r" :label="r" :value="r" />
                </el-select>
                <el-button link type="danger" @click="regionRows.splice(i, 1)">
                  <el-icon><Delete /></el-icon>
                </el-button>
              </div>
              <el-button class="region-add" text size="small" @click="regionRows.push({ model: '', region: '' })">
                {{ $t('nasub.uploadKeys.regionAddRow') }}
              </el-button>
              <div class="form-hint">{{ $t('nasub.uploadKeys.regionHint') }}</div>
            </div>
          </el-form-item>

          <!-- 代理功能：可选，随上传模式换文案——单个 = 一把密钥一个代理；
               批量 = 1 行全部共用 / 多行与密钥逐行对应（行数须一致）。
               随渠道 setting 冻结下发，留空 = 站点默认直连。 -->
          <el-form-item :label="proxyLabel">
            <el-input
              v-model="channelProxy"
              type="textarea"
              :rows="proxyRows"
              :maxlength="2048"
              :placeholder="proxyPh"
            />
            <div class="form-hint">{{ proxyHintText }}</div>
          </el-form-item>
        </section>
      </div>

      <div v-if="selectedType" class="submit-row">
        <span v-if="submitting" class="muted">{{ $t('nasub.uploadKeys.submitting') }}</span>
        <el-button type="primary" :loading="submitting" :disabled="!canSubmit" @click="submit">
          {{ activeTab === 'batch' ? $t('nasub.uploadKeys.submitBatch') : $t('nasub.uploadKeys.submitSingle') }}
        </el-button>
      </div>
    </el-form>

    <!-- 回执：计划命中 + 被排除站点 + 异步说明（本页只管上传；提交的推进
         现状与生命周期操作在密钥管理页） -->
    <UploadKeysResultDialog v-model:visible="resultVisible" :result="result" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Delete, UploadFilled } from '@element-plus/icons-vue'

import UploadKeysResultDialog from '@/components/nasub/UploadKeysResultDialog.vue'
import {
  listSupplyKeyOptions, uploadKeys,
  type SupplyKeyUploadOption, type SupplyKeyCreateResult
} from '@/api/nasub'
import {
  nextRequestId, scanKeys, UPLOAD_KEY_LINES_MAX, TPM_QUICK_VALUES, RPM_QUICK_VALUES,
  buildUploadPayload, typeTemplateOf, checkKeySegments, checkProxyLines,
  isVertexValue, buildRegionConfig, VERTEX_REGION_OPTIONS,
  SERVICE_ACCOUNT_MAX_FILES, SERVICE_ACCOUNT_MAX_BYTES,
  AWSB_FORMAT_SEGMENTS, AWSB_PLACEHOLDERS, AWSB_BATCH_PLACEHOLDERS,
  type UploadMode, type AwsbFormat
} from '@/constants/uploadKeys'

/**
 * 上传密钥面板（供应商工作台「渠道 · 上传密钥」页，v4 一屏版）：整页按
 * 视口高度定身——双栏平铺不折叠（左 = 渠道分类下拉 + 标签 + 高级选项
 * 【可用模型范围多选下拉 + 速率保护：RPM/TPM 两个并排下拉（不限 = 0 不
 * 限制）】；右 = 密钥配置【单个/批量分段控件 + 上传模板 + 密钥框/Vertex
 * 文件热区 + 部署地区】），提交行钉底常驻可见，正常桌面视口下不出现任何
 * 滚动条。分类候选由服务端 /upload-options 过滤——只出现「启用站点 × 启
 * 用推送规则 × 有可推模型 × 有类型码」的分类；标签留空自动生成（推送规
 * 则的「上游分组」不在此展示——运营概念，后台自动处理，供应商不选，空
 * = 全部接收分组）。Vertex 分类走双格式口径：密钥格式（服务账号 JSON /
 * API Key）× 录入方式（上传文件 / 粘贴文本）——文件多选拖拽、只在本地读
 * 取压行（每文件 ≤64KB、一次 ≤200 个），并出「部署地区」编辑器（默认区
 * 域下拉默认 global + 模型专用区域行）随 region 冻结下发；其余分类按上传
 * 模板给格式说明（tokenrio 口径：多行完整显示）、专属占位与逐行校验
 * （Azure 三段 / awsb 密钥形式二选一不混传 / awsb_proxy 行内 BaseURL 白名
 * 单）。上传那一刻即物化推送面：主表行存提交时所选模型，渠道子表行存
 * 「所选 ∩ 规则启用」的交集模型，优先级取提交者折扣分组——三口径都入库
 * 冻结。命中面由服务端展开成渠道任务异步推送，幂等键成功换新/失败保留。
 * 本页只管上传：提交的推进现状与生命周期操作在密钥管理页。
 */
defineOptions({ name: 'NaSubUploadKeysPanel' })

const { t } = useI18n()

const loadingTypes = ref(false)
const types = ref<SupplyKeyUploadOption[]>([])
const picked = ref('')
const label = ref('')
// 渠道外呼代理：可选（SOCKS5/HTTP），随渠道 setting 冻结下发；空 = 站点直连。
// 文案随上传模式切换：单个 = 一把一个；批量 = 1 行共用 / 多行逐行对应。
const channelProxy = ref('')
const proxyLabel = computed(() =>
  mode.value === 'batch' ? t('nasub.uploadKeys.proxyBatch') : t('nasub.uploadKeys.proxy')
)
const proxyPh = computed(() =>
  mode.value === 'batch' ? t('nasub.uploadKeys.proxyPh') : t('nasub.uploadKeys.proxyPhSingle')
)
const proxyHintText = computed(() =>
  mode.value === 'batch' ? t('nasub.uploadKeys.proxyHintBatch') : t('nasub.uploadKeys.proxyHint')
)
const proxyRows = computed(() => (mode.value === 'batch' ? 2 : 1))
const selectedModels = ref<string[]>([])
// 速率保护：RPM / TPM 两下拉的值（0 = 不限，随渠道 setting 冻结下发）
const tpm = ref(0)
const rpm = ref(0)

const categoryOptions = computed(() => types.value.map(item => ({ label: item.name, value: item.value })))

const selectedType = computed(() => types.value.find(item => item.value === picked.value))
// Vertex 分类：密钥双格式（服务账号 JSON / API Key）× 录入方式（上传文件 /
// 粘贴文本）+ 部署地区编辑器
const isVertex = computed(() => isVertexValue(selectedType.value?.value ?? ''))
const keyFormat = ref<'json' | 'apikey'>('json')
const inputMode = ref<'file' | 'paste'>('file')
const vertexFileInput = ref<HTMLInputElement | null>(null)
const saCount = ref(0)
const vertexFileBad = ref('')
// AWS 统一分类的三种密钥形式；带 Base URL 时支持内联与分栏输入。
const isAwsb = computed(() => selectedType.value?.value === 'awsb')
// 保留旧分类识别以兼容升级期间的缓存选项；新目录只有 awsb。
const isAwsbProxy = computed(() => selectedType.value?.value === 'awsb_proxy' ||
  (isAwsb.value && awsbFormat.value === 'baseurl'))
const awsbFormat = ref<AwsbFormat>('aksk')
const proxyInput = ref<'inline' | 'split'>('inline')
const proxyKey = ref('')
const proxyUrl = ref('')
watch(awsbFormat, () => {
  keyRaw.value = ''
  proxyKey.value = ''
  proxyUrl.value = ''
  proxyInput.value = 'inline'
  requestId.value = nextRequestId()
})
// 部署地区：默认区域下拉（默认 global）+ 模型专用区域行；上送值与站点侧
// GetModelRegion 同口径（纯字符串 / {"default":...}）
const regionDefault = ref('global')
const regionRows = ref<{ model: string; region: string }[]>([])
watch(picked, () => {
  // 换分类：密钥面整体重置（Vertex 双格式与部署地区一并回默认）
  selectedModels.value = []
  keyRaw.value = ''
  requestId.value = nextRequestId()
  keyFormat.value = 'json'
  inputMode.value = 'file'
  saCount.value = 0
  vertexFileBad.value = ''
  awsbFormat.value = 'aksk'
  proxyInput.value = 'inline'
  proxyKey.value = ''
  proxyUrl.value = ''
  regionDefault.value = 'global'
  regionRows.value = []
})
const activeTab = ref<'single' | 'batch'>('single')
const keyRaw = ref('')
const submitting = ref(false)
const requestId = ref(nextRequestId())

onMounted(async() => {
  loadingTypes.value = true
  try {
    // 上号选项（工作台自己的门 /upload-options）：服务端只回接得了单的
    // 分类（启用站点 × 启用规则 × 有可推模型 × 有类型码），默认选第一项
    const res = await listSupplyKeyOptions()
    types.value = res.data ?? []
    if (types.value.length > 0) {
      picked.value = types.value[0].value
    }
  } finally {
    loadingTypes.value = false
  }
})

const mode = computed<UploadMode>(() => (activeTab.value === 'batch' ? 'batch' : 'single'))
const scan = computed(() => scanKeys(keyRaw.value))
// 密钥单元计数：Vertex 上传文件 = 已读文件数；代理分开填写 = 两栏都填才
// 有一把；其余走文本扫描
const effectiveKeyCount = computed(() => {
  if (isVertex.value && inputMode.value === 'file') return saCount.value
  if (isAwsbProxy.value && proxyInput.value === 'split') {
    return proxyKey.value.trim() !== '' && proxyUrl.value.trim() !== '' ? 1 : 0
  }
  return scan.value.keys.length
})
// 分开填写：提交时拼回同行内联格式「APIKey<空格>BaseURL」，后端零改动
const splitKeyLine = computed(() => `${proxyKey.value.trim()} ${proxyUrl.value.trim()}`)
const proxySplitOk = computed(() =>
  proxyKey.value.trim() !== '' && proxyUrl.value.trim() !== '' &&
  checkProxyLines([splitKeyLine.value]).bad === 0
)
// 单个上传的多行守卫：多行且不是 JSON 凭据 = 把几把密钥当了一把（与后端
// single_multi 同口径），前置拦下不发请求。JSON 凭据（含缩进美化过的整段
// 服务账号）整体是一把，不拦也不逐行校验；Vertex 上传文件模式每文件压成
// 一行（单个 Tab 只取一个文件），不拦；Vertex 粘贴文本里逐行贴多个服务账
// 号 = 多把，同样拦下——单个只收「整体一份 JSON」；代理分开填写天生一把。
const vertexMultiJsonBad = computed(() => {
  if (!isVertex.value || inputMode.value === 'file' || keyFormat.value !== 'json') return false
  if (mode.value !== 'single') return false
  const raw = keyRaw.value.trim()
  if (raw === '' || !raw.includes('\n')) return false
  try {
    // 整体是一份 JSON（含缩进美化）= 一把
    JSON.parse(raw)
    return false
  } catch {
    // 整体不是一份 JSON：逐行都各自是 JSON = 逐行贴了多把
  }
  const lines = raw.split(/\r?\n/).map(s => s.trim()).filter(Boolean)
  return lines.length > 1 && lines.every(l => {
    try { JSON.parse(l); return true } catch { return false }
  })
})
const singleMultiBad = computed(() => {
  if (isAwsbProxy.value && proxyInput.value === 'split') return false
  // Vertex 上传文件模式：单个 Tab 只许一把（批量选了多文件再切回单个也拦）
  if (isVertex.value && inputMode.value === 'file') {
    return mode.value === 'single' && saCount.value > 1
  }
  if (vertexMultiJsonBad.value) return true
  const raw = keyRaw.value.trim()
  return mode.value === 'single' && scan.value.count > 1 &&
    !raw.startsWith('{') && !raw.startsWith('[')
})

// ---- Vertex 服务账号文件：多选拖拽，只在本地读取——每个文件 JSON.parse
// 校验后压成一行（多个服务账号 = 多行，与批量逐行口径同源）；单文件超
// 64KB、一次超 200 个、解析失败都点名拒绝。单个上传只取第一个文件。----
function onVertexFiles(ev: Event) {
  const input = ev.target as HTMLInputElement
  readVertexFiles(Array.from(input.files ?? []))
  input.value = ''
}
function onVertexDrop(ev: DragEvent) {
  readVertexFiles(Array.from(ev.dataTransfer?.files ?? []))
}
function readVertexFiles(files: File[]) {
  if (files.length === 0) return
  const cap = mode.value === 'single' ? 1 : SERVICE_ACCOUNT_MAX_FILES
  const picked = files.slice(0, cap)
  if (files.length > cap) {
    vertexFileBad.value = t('nasub.uploadKeys.fileTooMany', { n: cap })
  } else {
    vertexFileBad.value = ''
  }
  const lines: string[] = []
  let pending = picked.length
  for (const file of picked) {
    if (file.size > SERVICE_ACCOUNT_MAX_BYTES) {
      vertexFileBad.value = t('nasub.uploadKeys.fileTooBig', { name: file.name })
      continue
    }
    const reader = new FileReader()
    reader.onload = () => {
      try {
        const obj = JSON.parse(String(reader.result ?? ''))
        if (obj === null || typeof obj !== 'object') throw new Error('not an object')
        lines.push(JSON.stringify(obj))
      } catch {
        vertexFileBad.value = t('nasub.uploadKeys.fileBadJson', { name: file.name })
      } finally {
        pending -= 1
        if (pending === 0) {
          keyRaw.value = lines.join('\n')
          saCount.value = lines.length
        }
      }
    }
    reader.onerror = () => {
      vertexFileBad.value = t('nasub.uploadKeys.fileBadJson', { name: file.name })
      pending -= 1
      if (pending === 0) {
        keyRaw.value = lines.join('\n')
        saCount.value = lines.length
      }
    }
    reader.readAsText(file)
  }
}
function clearVertexFiles() {
  saCount.value = 0
  keyRaw.value = ''
  vertexFileBad.value = ''
}

// 部署地区上送值：空专用行 = 纯默认区域字符串；有专用行 = JSON（default
// 在前，与站点侧解析同口径）
const regionPayload = computed(() => buildRegionConfig(regionDefault.value, regionRows.value))

// ---- 上传模板：随所选分类的目录 value 取格式口径（说明/占位/校验/JSON 上
// 传），未知 value 走通用模板----
const typeTemplate = computed(() => typeTemplateOf(selectedType.value?.value ?? ''))
// 生效段数：awsb 随密钥形式切换（AK/SK 两段 / ABSK 单段 / 混传不校验）
const activeSegments = computed(() =>
  isAwsb.value ? AWSB_FORMAT_SEGMENTS[awsbFormat.value] : typeTemplate.value.segments
)
const typeHint = computed(() => {
  if (isAwsb.value && !isAwsbProxy.value) {
    const keys: Record<AwsbFormat, string> = { aksk: 'awsbAksk', absk: 'awsbAbsk', baseurl: 'awsb_proxy' }
    return t(`nasub.uploadKeys.typeHints.${keys[awsbFormat.value]}`)
  }
  if (isAwsbProxy.value) {
    return t(proxyInput.value === 'split'
      ? 'nasub.uploadKeys.typeHints.awsbProxySplit'
      : 'nasub.uploadKeys.typeHints.awsb_proxy')
  }
  const hintKey = typeTemplate.value.hintKey
  return t(`nasub.uploadKeys.typeHints.${hintKey || 'generic'}`)
})
const keyPlaceholder = computed(() => {
  // AWS Bedrock：占位随密钥形式切换
  if (isAwsb.value) {
    return mode.value === 'single'
      ? AWSB_PLACEHOLDERS[awsbFormat.value]
      : AWSB_BATCH_PLACEHOLDERS[awsbFormat.value]
  }
  // Vertex API Key 格式：纯 AIza 逐行占位（JSON 格式沿用模板占位）
  if (isVertex.value && keyFormat.value === 'apikey') {
    return mode.value === 'single' ? 'AIza-xxx' : 'AIza-xxx1\nAIza-xxx2'
  }
  const own = mode.value === 'single'
    ? typeTemplate.value.placeholderSingle
    : typeTemplate.value.placeholderBatch
  return own || t(mode.value === 'single' ? 'nasub.uploadKeys.singlePh' : 'nasub.uploadKeys.batchPh')
})
// Vertex API Key 格式的说明（JSON 格式沿用各分类模板说明）
const vertexApikeyHint = computed(() => t('nasub.uploadKeys.vertexApikeyHint'))

// 逐行校验：awsb 随密钥形式切段数；awsb_proxy 内联走行内 BaseURL 白名单；
// 其余按模板段数（批量逐行，单个整段一把；JSON 凭据不按行拆，跳过）
const checkLines = computed(() => {
  if (isAwsbProxy.value && proxyInput.value === 'split') return []
  if (isAwsbProxy.value) {
    if (mode.value === 'batch') return scan.value.keys
    const raw = keyRaw.value.trim()
    return raw === '' ? [] : [raw]
  }
  if (activeSegments.value === 0) return []
  if (mode.value === 'batch') return scan.value.keys
  const raw = keyRaw.value.trim()
  if (raw === '' || raw.startsWith('{') || raw.startsWith('[')) return []
  return [raw]
})
const segCheck = computed(() => checkKeySegments(activeSegments.value, checkLines.value))
const proxyCheck = computed(() =>
  isAwsbProxy.value ? checkProxyLines(checkLines.value) : { bad: 0, firstBad: 0 }
)

const modelOptions = computed(() => (selectedType.value?.models ?? []).map(model => ({ label: model, value: model })))

const canSubmit = computed(() =>
  !submitting.value && !!selectedType.value && effectiveKeyCount.value > 0 && !singleMultiBad.value &&
  segCheck.value.bad === 0 && proxyCheck.value.bad === 0 &&
  (!isAwsbProxy.value || proxyInput.value !== 'split' || proxySplitOk.value) &&
  (!isVertex.value || !vertexFileBad.value) &&
  selectedModels.value.length > 0 &&
  (mode.value === 'single' || effectiveKeyCount.value <= UPLOAD_KEY_LINES_MAX)
)

const resultVisible = ref(false)
const result = ref<SupplyKeyCreateResult>({ label: '', replayed: false, keyCount: 0, tasks: 0, matches: [], skipped: [] })

async function submit() {
  if (submitting.value) return
  if (!canSubmit.value) {
    ElMessage.warning(t(selectedType.value && selectedModels.value.length === 0
      ? 'nasub.uploadKeys.modelsNone'
      : 'nasub.uploadKeys.categoryNeed'))
    return
  }
  submitting.value = true
  try {
    const payload = buildUploadPayload({
      channelType: picked.value,
      label: label.value,
      mode: mode.value,
      key: isAwsbProxy.value && proxyInput.value === 'split' ? splitKeyLine.value : keyRaw.value,
      models: selectedModels.value, tpm: tpm.value, rpm: rpm.value,
      ...(isVertex.value ? { region: regionPayload.value } : {}),
      proxy: channelProxy.value,
      requestId: requestId.value
    })
    const res = await uploadKeys(payload)
    result.value = res.data
    resultVisible.value = true
    // 成功（含回放）即弃键：同一文本再贴是新提交；失败保留，重试由服务端去重
    requestId.value = nextRequestId()
    keyRaw.value = ''
    proxyKey.value = ''
    proxyUrl.value = ''
  } catch {
    // 失败：错误已由请求拦截器上报；幂等键与密钥原样保留——修复网络后
    // 直接重提，服务端按同一键去重，不会重复建行。
  } finally {
    submitting.value = false
  }
}
</script>

<style lang="scss" scoped>

.muted { color: var(--el-text-color-secondary); }

// 一屏定身：表单高度 = 视口 - 页头（导航 + 面包屑 + 页面留白）。内容按
// 常规桌面视口设计成不溢出；极矮窗口下栏内滚动只是兜底，不是常态。
.keys-form {
  display: flex;
  flex-direction: column;
  height: calc(100dvh - var(--upload-page-offset, 74px));
  max-width: 1200px;
  margin: 0 auto;
  container-type: inline-size;
}

// 双栏平铺：左 = 渠道配置 + 高级选项，右 = 密钥配置（含部署地区）；
// 两栏等高拉伸，窄容器叠单列
.upload-grid {
  flex: 1 1 auto;
  min-height: 0;
  display: grid;
  grid-template-columns: minmax(0, 44fr) minmax(0, 56fr);
  gap: 14px;
  align-items: stretch;
}

@container (max-width: 720px) {
  .upload-grid { grid-template-columns: 1fr; }
}

.pane {
  min-width: 0;
  min-height: 0;
  padding: 16px 18px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: var(--el-bg-color);
  overflow: auto;

  :deep(.el-form-item) { margin-bottom: 10px; }
  :deep(.el-form-item:last-child) { margin-bottom: 0; }
  :deep(.el-form-item__label) {
    font-weight: 600;
    padding-bottom: 2px;
    margin-bottom: 4px;
    line-height: 20px;
  }
}

.pane-heading {
  margin: 0 0 8px;
  font-size: 14px;
  font-weight: 650;
}

// 密钥栏头部：标题 + 单个/批量分段控件同行
.pane-heading-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 8px;

  .pane-heading { margin: 0; }
}

.mode-toggle { flex: 0 0 auto; }

// 高级选项分区标题：一行「文字 + 细线」，直显不折叠
.advanced-divider {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 12px 0 12px;
  font-size: 12px;
  font-weight: 600;
  color: var(--el-text-color-secondary);

  &::after {
    content: '';
    flex: 1;
    height: 1px;
    background: var(--el-border-color-lighter);
  }
}

.category-select,
.models-select,
.label-input { width: 100%; }

// 分类格式说明：完整文本（换行保留、长串可折行），不截断
.template-alert {
  margin: 0 0 8px;
  width: 100%;
  line-height: 1.55;
  overflow-wrap: anywhere;

  :deep(.el-alert__content) {
    min-width: 0;
    padding: 4px 10px;
    font-size: 12px;
  }
}

.alert-body { white-space: pre-line; }

// 速率保护：RPM / TPM 两个并排下拉（各占一半，不限 = 0 不限制）
.rate-fields {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 10px;
  width: 100%;
}

.rate-field {
  min-width: 0;

  .rate-name {
    display: block;
    font-size: 12px;
    color: var(--el-text-color-secondary);
    margin-bottom: 4px;
  }
}

.rate-select { width: 100%; }

// Vertex JSON 凭据上传区（拖拽 + 点击多选；文件只在本地读取压行）：
// 内容整体居中——图标 / 主标题 / 限制提示三行都水平居中，提示不顶到虚线框
.key-upload-zone {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  min-height: 128px;
  padding: 16px;
  margin-top: 4px;
  text-align: center;
  border: 1px dashed var(--el-border-color);
  border-radius: var(--ga-radius);
  color: var(--el-text-color-secondary);
  font-size: 13px;
  cursor: pointer;
  transition: border-color 0.2s, color 0.2s;

  &:hover {
    border-color: var(--el-color-primary);
    color: var(--el-color-primary);

    .drop-title { color: var(--el-color-primary); }
  }

  &.dropzone {
    .el-icon { font-size: 26px; }

    .drop-title {
      font-size: 13px;
      color: var(--el-text-color-regular);
    }
  }

  .drop-hint {
    max-width: 560px;
    margin: 0 auto;
  }

  .sa-picked {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--el-color-primary);
  }
}

// Vertex 密钥格式 × 录入方式切换行
.key-format-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  width: 100%;
  margin-bottom: 4px;

  .key-format-label { color: var(--el-text-color-secondary); font-size: 13px; }
}

// 代理「分开填写」两栏（API Key + Base URL）
.proxy-split {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;

  .proxy-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    width: 100%;

    .proxy-label {
      font-size: 13px;
      color: var(--el-text-color-primary);
      font-weight: 600;
    }
  }
}

// 部署地区编辑器（仅 Vertex 分类）：默认区域下拉 + 模型专用区域行，
// 下拉可筛选可自建
.region-edit {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
}

.region-default-row {
  display: flex;
  align-items: center;
  gap: 10px;

  .region-label {
    flex: 0 0 auto;
    font-weight: 600;
    color: var(--el-text-color-primary);
    font-size: 13px;
  }
}

.region-select,
.region-row-select { flex: 1 1 auto; min-width: 0; }

.region-rows-label {
  font-weight: 600;
  color: var(--el-text-color-primary);
  font-size: 13px;
  margin-top: 4px;
}

.region-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  gap: 8px;
  align-items: center;
}

.region-add { align-self: flex-start; }

.form-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--el-text-color-secondary);
  width: 100%;

  .hint-danger { color: var(--el-color-danger); }
}

// 提交行：钉在表单底部（表单高度锁定视口内），常驻可见不用下滑
.submit-row {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 12px;
  flex: 0 0 auto;
  padding: 10px 2px 0;
  min-height: 44px;
  border-top: 1px solid var(--el-border-color-light);
}

.hint-danger { color: var(--el-color-danger); }
</style>
