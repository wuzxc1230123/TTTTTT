<template>
  <div class="site-panel">
    <!-- 说明条：站点的用途、Token 复用与禁用口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.site.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 三个动作（修改/测试连接/推送规则）按 12px 间距 + 触发器实测
             需要 ~270px：190 曾把它们折进「更多」，推送规则入口从此看不见 -->
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.site.searchName')">
              <el-input v-model="table.query.name" clearable :placeholder="$t('nasub.site.namePh')" />
            </el-form-item>
            <el-form-item :label="$t('nasub.site.searchStatus')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.site.statusAll')">
                <el-option :label="$t('nasub.site.statusEnabled')" value="enabled" />
                <el-option :label="$t('nasub.site.statusDisabled')" value="disabled" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button type="primary" @click="openAdd">{{ $t('nasub.site.addTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.site.colName')" prop="name" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="name-cell">{{ row.name }}</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.site.colPlatform')" prop="platform" width="210">
            <template #default="{ row }">
              <el-tag :type="row.platform === 'newapi_login' ? 'warning' : 'primary'">
                {{ $t(row.platform === 'newapi_login' ? 'nasub.site.platformLogin' : 'nasub.site.platformToken') }}
              </el-tag>
            </template>
          </el-table-column>
          <!-- 状态即开关：停用立即退出推送目标清单 -->
          <el-table-column :label="$t('nasub.site.colStatus')" prop="enabled" width="90">
            <template #default="{ row }">
              <el-switch v-model="row.enabled" :disabled="rowBusy(row.id)" @change="toggleStatus(row)" />
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
            <el-button link type="primary" :disabled="rowBusy(row.id)" @click="testRow(row)">
              {{ $t('nasub.site.test') }}
            </el-button>
            <el-button link type="primary" @click="openRules(row)">
              {{ $t('nasub.site.pushRules.open') }}
            </el-button>
          </template>

          <template #empty>
            <div class="muted">{{ $t('nasub.site.emptyHint') }}</div>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 推送规则弹窗：每渠道分类一行（分组/分流/折扣/不推模型/启停） -->
    <SiteRulesDialog v-model:visible="rulesVisible" :site="rulesSite" />

    <!-- 全接口探测结果弹窗：按降级组逐项回报；组全挂报错条置顶 -->
    <el-dialog
      v-model="probe.visible"
      :title="probe.title"
      width="720px"
      top="8vh"
      append-to-body
      class="ga-dlg"
    >
      <el-alert
        v-if="probe.failedGroups.length"
        type="error"
        :closable="false"
        class="probe-error"
        :title="$t('nasub.site.probe.errorTitle')"
      >
        <template #default>
          <div v-for="g in probe.failedGroups" :key="g.key">
            {{ $t('nasub.site.probe.group.' + g.key) }}：{{ g.detail || $t('nasub.site.probe.errorGroupAll') }}
          </div>
        </template>
      </el-alert>
      <div class="probe-groups">
        <el-tag
          v-for="g in probe.groups"
          :key="g.key"
          size="small"
          :type="groupTagType(g.verdict)"
        >{{ $t('nasub.site.probe.group.' + g.key) }} · {{ $t('nasub.site.probe.verdict.' + g.verdict) }}</el-tag>
      </div>
      <el-table :data="probe.rows" size="small" max-height="440">
        <el-table-column :label="$t('nasub.site.probe.colName')" width="130">
          <template #default="{ row }">{{ $t('nasub.site.probe.key.' + row.key) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.site.probe.colGroup')" width="90">
          <template #default="{ row }">{{ $t('nasub.site.probe.group.' + row.group) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.site.probe.colResult')" width="90" align="center">
          <template #default="{ row }">
            <el-tag v-if="row.pending" type="primary" size="small" effect="plain">{{ $t('nasub.site.probe.pending') }}</el-tag>
            <el-tag v-else-if="row.skipped" type="info" size="small">{{ $t('nasub.site.probe.skip') }}</el-tag>
            <el-tag v-else-if="row.ok && row.warn" type="warning" size="small">{{ $t('nasub.site.probe.warn') }}</el-tag>
            <el-tag v-else-if="row.ok" type="success" size="small">{{ $t('nasub.site.probe.ok') }}</el-tag>
            <el-tag v-else type="danger" size="small">{{ $t('nasub.site.probe.fail') }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.site.probe.colCost')" width="80" align="right">
          <template #default="{ row }">{{ row.ms }} ms</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.site.probe.colDetail')" min-width="260" show-overflow-tooltip>
          <template #default="{ row }">{{ row.detail }}</template>
        </el-table-column>
      </el-table>
      <div class="form-hint probe-hint">{{ $t('nasub.site.probe.modulesHint') }}</div>
      <div class="form-hint probe-hint">{{ $t('nasub.site.probe.hint') }}</div>
      <template #footer>
        <el-button @click="probe.visible = false">{{ $t('common.dialogCancel') }}</el-button>
      </template>
    </el-dialog>

    <!-- 添加/编辑共用弹窗：平台类型随时可切（切型必须换凭据），凭据区
         随类型切换；添加时现场探测（失败拒绝保存），编辑时凭据留空保持原值 -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.site.editTitle') : $t('nasub.site.addTitle')"
      width="560px"
      top="10vh"
      append-to-body
      :close-on-click-modal="false"
      class="ga-dlg"
    >
      <el-form ref="formRef" v-loading="saving" :model="form" :rules="rules" label-width="auto">
        <!-- 平台类型：建站选定后不可改（凭据形态与探测分流跟类型走，选错停用重建） -->
        <el-form-item :label="$t('nasub.site.formPlatform')" prop="platform">
          <el-radio-group v-model="form.platform" :disabled="!!form.id">
            <el-radio-button value="newapi_token">{{ $t('nasub.site.platformToken') }}</el-radio-button>
            <el-radio-button value="newapi_login">{{ $t('nasub.site.platformLogin') }}</el-radio-button>
          </el-radio-group>
          <div class="form-hint">{{ form.id ? $t('nasub.site.editPlatformHint') : $t('nasub.site.platformHint') }}</div>
        </el-form-item>
        <!-- 结算方式：建站选定后不可改（换方式须删站重加，基线才能干净落位） -->
        <el-form-item :label="$t('nasub.site.formSettleMode')" prop="settleMode">
          <el-radio-group v-model="form.settleMode" :disabled="!!form.id">
            <el-radio-button value="log">{{ $t('nasub.site.settleLog') }}</el-radio-button>
            <el-radio-button value="quota_daily">{{ $t('nasub.site.settleQuotaDaily') }}</el-radio-button>
          </el-radio-group>
          <div class="form-hint">{{ form.id ? $t('nasub.site.settleEditHint') : $t('nasub.site.settleHint') }}</div>
        </el-form-item>
        <!-- 模块 API 勾选：勾了的模块才探测与调用；结算方式依赖的模块锁定
             不可取消；必要模块以禁用勾选框常显标注（始终启用，不进提交） -->
        <el-form-item :label="$t('nasub.site.formModules')">
          <el-checkbox-group v-model="form.modules">
            <el-checkbox
              v-for="m in moduleOptions"
              :key="m.value"
              :value="m.value"
              :disabled="requiredModules.includes(m.value)"
            >{{ $t('nasub.site.module.' + m.value) }}</el-checkbox>
          </el-checkbox-group>
          <div class="required-modules">
            <span class="required-label">{{ $t('nasub.site.requiredModulesLabel') }}</span>
            <el-checkbox
              v-for="m in requiredModuleOptions"
              :key="m.value"
              :value="m.value"
              :model-value="true"
              disabled
            >{{ $t('nasub.site.module.' + m.value) }}</el-checkbox>
          </div>
          <div class="form-hint min-modules-hint">{{ $t(form.settleMode === 'quota_daily' ? 'nasub.site.modulesMinQuota' : 'nasub.site.modulesMinLog') }}</div>
          <div class="form-hint">{{ $t('nasub.site.modulesHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.site.formName')" prop="name">
          <el-input v-model="form.name" clearable :maxlength="64" :placeholder="$t('nasub.site.formNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.site.formBaseUrl')" prop="baseUrl">
          <el-input v-model="form.baseUrl" clearable :placeholder="$t('nasub.site.baseUrlPh')" />
          <div v-if="urlChanged" class="form-hint baseUrl-changed-hint">{{ $t('nasub.site.baseUrlChangedHint') }}</div>
        </el-form-item>

        <!-- 凭据区随平台类型切换；类型未变的编辑留空 = 保持原值 -->
        <template v-if="form.platform === 'newapi_token'">
          <el-form-item :label="$t('nasub.site.formToken')" prop="token">
            <el-input
              v-model="form.token"
              type="password"
              show-password
              clearable
              :placeholder="credOptional ? $t('nasub.site.tokenKeepPh') : $t('nasub.site.tokenPh')"
            />
          </el-form-item>
        </template>
        <template v-else>
          <el-form-item :label="$t('nasub.site.formUsername')" prop="username">
            <el-input v-model="form.username" clearable :maxlength="64" :placeholder="$t('nasub.site.usernamePh')" />
          </el-form-item>
          <el-form-item :label="$t('nasub.site.formPassword')" prop="password">
            <el-input
              v-model="form.password"
              type="password"
              show-password
              clearable
              :placeholder="credOptional ? $t('nasub.site.passwordKeepPh') : $t('nasub.site.passwordPh')"
            />
          </el-form-item>
        </template>
        <div class="form-hint cred-hint">
          {{ form.id ? $t('nasub.site.editCredHint') : $t('nasub.site.formHint') }}
        </div>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :disabled="saving" @click="submit">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import SiteRulesDialog from '@/components/nasub/SiteRulesDialog.vue'
import { useTable } from '@/composables'
import {
  listSites, addSite, updateSite, setSiteStatus, startSiteTest, pollSiteTest,
  type SiteItem, type SitePlatform, type SiteProbeRow, type SiteProbeGroup,
  type SiteModule, type SiteSettleMode
} from '@/api/nasub'

/**
 * 站点管理面板（/nasub/admin/sites，配置与运维目录下）：登记待对接的
 * New API 站点。状态列是开关——停用立即退出推送目标清单；添加/修改时
 * 后端现场探测凭据（失败拒绝保存），账号密码站点的登录会话随保存持久化，
 * 后续连接复用令牌，不重复申请。
 */
defineOptions({ name: 'NaSubSitePanel' })

const { t } = useI18n()

const table = useTable<SiteItem, { name?: string; status?: string }>({
  api: q => listSites({
    name: q.name, status: q.status, pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  // 状态筛选默认「启用」：进页面先看在推送的站点，停用的按需再查
  defaultQuery: () => ({ name: undefined, status: 'enabled' })
})

const saving = ref(false)
// 推送规则弹窗：挂在当前行上（打开即拉规则与分组缓存）
const rulesVisible = ref(false)
const rulesSite = ref<SiteItem | null>(null)
function openRules(row: SiteItem) {
  rulesSite.value = row
  rulesVisible.value = true
}
// 启停/测试按行显示 busy：共享 saving 曾把全部行的开关一起禁用，看不出哪行在忙。
const pendingRows = ref<Set<number>>(new Set())
const rowBusy = (id: number) => pendingRows.value.has(id)

// ---- 添加 / 编辑（共用弹窗）----
const formRef = ref<FormInstance>()
const form = reactive<{
  visible: boolean; id: number | null; platform: SitePlatform
  settleMode: SiteSettleMode; modules: SiteModule[]
  name: string; baseUrl: string; token: string; username: string; password: string
}>({
  visible: false, id: null, platform: 'newapi_token',
  settleMode: 'log', modules: ['logRead', 'stateRead', 'board', 'catalog'],
  name: '', baseUrl: '', token: '', username: '', password: ''
})

// ---- 模块勾选与结算方式联动 ----
const moduleOptions: { value: SiteModule }[] = [
  { value: 'logRead' }, { value: 'stateRead' }, { value: 'board' }, { value: 'catalog' }
]
// 必要模块标注（站点最低要求）：始终启用、始终探测，不进勾选提交
const requiredModuleOptions: { value: 'status' | 'auth' | 'pushWrite' }[] = [
  { value: 'status' }, { value: 'auth' }, { value: 'pushWrite' }
]
// 结算方式的硬约束模块（最低接口组合，用户口径）：两种方式都必含分组；
// 方式1（log）靠日志读取，方式2（quota_daily）靠渠道读取——勾选框锁定为必勾。
const requiredModules = computed<SiteModule[]>(() =>
  form.settleMode === 'quota_daily' ? ['stateRead', 'catalog'] : ['logRead', 'catalog']
)
watch(requiredModules, ms => {
  for (const m of ms) {
    if (!form.modules.includes(m)) form.modules.push(m)
  }
})

// 凭据可留空 = 编辑且地址没动（平台类型建站选定不可切；模板 placeholder
// 与校验共用）。地址一改凭据即必填：后端规则「地址变更需同时填写新凭据」
// （换地址=换部署，旧凭据未必在新地址有效；保存时会拿新地址探测验证），
// 这里前置拦截，不让人吃了 toast 才知道。
const originalBaseUrl = ref('')
const urlChanged = computed(() =>
  !!form.id && form.baseUrl.trim().replace(/\/+$/, '') !== originalBaseUrl.value
)
const credOptional = computed(() => !!form.id && !urlChanged.value)

// 校验随编辑态变化
const rules = computed<FormRules>(() => {
  const optional = credOptional.value
  const r: FormRules = {
    name: [
      { required: true, message: () => t('nasub.site.rules.nameRequired'), trigger: 'blur' },
      { max: 64, message: () => t('nasub.site.rules.nameMax'), trigger: 'blur' }
    ],
    baseUrl: [
      { required: true, message: () => t('nasub.site.rules.baseUrlRequired'), trigger: 'blur' },
      {
        validator: (_rule, value: string, callback) => {
          if (!value || /^https?:\/\/.+/.test(value.trim())) callback()
          else callback(new Error(t('nasub.site.rules.baseUrlFormat')))
        },
        trigger: 'blur'
      }
    ]
  }
  if (form.platform === 'newapi_token') {
    r.token = optional
      ? []
      : [{ required: true, message: () => t('nasub.site.rules.tokenRequired'), trigger: 'blur' }]
  } else {
    r.username = optional
      ? []
      : [{ required: true, message: () => t('nasub.site.rules.usernameRequired'), trigger: 'blur' }]
    r.password = optional
      ? []
      : [{ required: true, message: () => t('nasub.site.rules.passwordRequired'), trigger: 'blur' }]
  }
  return r
})

function openAdd() {
  form.id = null
  form.platform = 'newapi_token'
  form.settleMode = 'log'
  form.modules = ['logRead', 'stateRead', 'board', 'catalog']
  form.name = ''
  form.baseUrl = ''
  originalBaseUrl.value = ''
  form.token = ''
  form.username = ''
  form.password = ''
  form.visible = true
  formRef.value?.clearValidate()
}

function openEdit(row: SiteItem) {
  form.id = row.id
  form.platform = row.platform
  form.settleMode = row.settleMode || 'log'
  // 后端空清单 = 全开：编辑态展开成全选，避免保存时把存量「全开」缩成勾选子集
  form.modules = row.modules?.length ? [...row.modules] : ['logRead', 'stateRead', 'board', 'catalog']
  form.name = row.name
  form.baseUrl = row.baseUrl
  originalBaseUrl.value = row.baseUrl
  form.token = ''
  form.username = ''
  form.password = ''
  form.visible = true
  formRef.value?.clearValidate()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  saving.value = true
  try {
    // 凭据留空不上送 = 保持原值（编辑态）；地址修剪尾斜杠与空白；结算方式
    // 建站后不可改（编辑态不上送）；模块勾选始终上送（未提交 = 后端保持原值，
    // 这里总是让用户看到并保存当前勾选面）
    const data = {
      name: form.name.trim(),
      baseUrl: form.baseUrl.trim().replace(/\/+$/, ''),
      platform: form.platform,
      modules: [...form.modules],
      ...(form.id ? {} : { settleMode: form.settleMode }),
      ...(form.platform === 'newapi_token'
        ? (form.token.trim() ? { token: form.token.trim() } : {})
        : {
          ...(form.username.trim() ? { username: form.username.trim() } : {}),
          ...(form.password ? { password: form.password } : {})
        })
    }
    if (form.id) {
      await updateSite(form.id, data)
    } else {
      await addSite(data)
    }
    ElMessage.success(t('nasub.site.saveOk'))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
}

// ---- 启停：失败回滚开关（响应已被拦截器上报，这里只还原状态）----
async function toggleStatus(row: SiteItem) {
  pendingRows.value.add(row.id)
  try {
    await setSiteStatus(row.id, row.enabled)
    ElMessage.success(t(row.enabled ? 'nasub.site.enableOk' : 'nasub.site.disableOk'))
    await table.getList()
  } catch {
    row.enabled = !row.enabled
  } finally {
    pendingRows.value.delete(row.id)
  }
}

// ---- 测试连接：异步探测——点按钮立即弹窗（pending 骨架 + 组徽章），
// 后台边测边填充，轮询到 done 弹一条摘要消息；轮询器随弹窗关闭清理。 ----
const probe = reactive<{
  visible: boolean; title: string; rows: SiteProbeRow[]
  groups: SiteProbeGroup[]; failedGroups: SiteProbeGroup[]; done: boolean
}>({ visible: false, title: '', rows: [], groups: [], failedGroups: [], done: false })
let probeTimer: ReturnType<typeof setInterval> | null = null

function stopProbePolling() {
  if (probeTimer) {
    clearInterval(probeTimer)
    probeTimer = null
  }
}

watch(() => probe.visible, visible => {
  if (!visible) stopProbePolling()
})
onBeforeUnmount(stopProbePolling)

function groupTagType(verdict: SiteProbeGroup['verdict']) {
  if (verdict === 'pass') return 'success'
  if (verdict === 'degrade') return 'warning'
  if (verdict === 'fail') return 'danger'
  return 'info'
}

function applyProbeReport(rows: SiteProbeRow[], groups: SiteProbeGroup[]) {
  probe.rows = rows ?? []
  probe.groups = groups ?? []
  probe.failedGroups = probe.groups.filter(g => g.verdict === 'fail')
}

function summarizeProbe(groups: SiteProbeGroup[]): { type: 'success' | 'warning' | 'error'; text: string } | null {
  const failed = groups.filter(g => g.verdict === 'fail')
  const degraded = groups.filter(g => g.verdict === 'degrade')
  const passed = groups.filter(g => g.verdict === 'pass')
  if (!groups.length) return null
  const names = (list: SiteProbeGroup[]) => list.map(g => t('nasub.site.probe.group.' + g.key)).join('、')
  if (failed.length) {
    return { type: 'error', text: t('nasub.site.probe.testFail', { groups: names(failed) }) }
  }
  if (degraded.length) {
    return { type: 'warning', text: t('nasub.site.probe.testDegrade', { groups: names(degraded) }) }
  }
  return { type: 'success', text: t('nasub.site.probe.testOk', { count: passed.length }) }
}

async function testRow(row: SiteItem) {
  pendingRows.value.add(row.id)
  try {
    const res = await startSiteTest(row.id)
    probe.title = t('nasub.site.probe.title', { name: row.name })
    probe.done = false
    applyProbeReport(res.data.list, res.data.groups)
    probe.visible = true
    // 1s 轮询渐进填充，done 后收手并补一条摘要消息（后端同站在途任务去重，双击无害）
    stopProbePolling()
    probeTimer = setInterval(async() => {
      if (!probe.visible || probe.done) return stopProbePolling()
      try {
        const r = await pollSiteTest(row.id, res.data.probeId)
        applyProbeReport(r.data.list, r.data.groups)
        if (r.data.done) {
          probe.done = true
          stopProbePolling()
          const s = summarizeProbe(r.data.groups ?? [])
          if (s) ElMessage({ type: s.type, message: s.text })
        }
      } catch {
        // 任务过期等业务错：拦截器已报错文案，停轮询留当前快照
        stopProbePolling()
        probe.done = true
      }
    }, 1000)
  } finally {
    pendingRows.value.delete(row.id)
  }
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.muted { color: var(--el-text-color-secondary); }

.name-cell { font-weight: 600; }

.form-hint {
  font-size: 12px;
  line-height: 1.5;
  color: var(--el-text-color-secondary);
  width: 100%;
}

.cred-hint { margin: -8px 0 0; }

// 必要模块标注行：与可选勾选框同排观感，淡色标签区隔
.required-modules {
  width: 100%;
  margin-top: 2px;

  .required-label {
    font-size: 12px;
    color: var(--el-text-color-secondary);
    margin-right: 8px;
  }

  :deep(.el-checkbox) {
    height: auto;
    margin-right: 14px;
  }
}

.min-modules-hint {
  color: var(--el-color-warning);
  margin-top: 2px;
}

.probe-hint { margin: 8px 0 0; }

.probe-error { margin-bottom: 8px; }

.probe-groups {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 8px;
}
</style>
