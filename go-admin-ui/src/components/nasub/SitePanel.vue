<template>
  <div class="site-panel">
    <!-- 说明条：站点的用途、Token 复用与禁用口径 -->
    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.site.hint') }}</el-alert>

    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <!-- 三个动作（修改/测试连接/推送规则）按 12px 间距 + 触发器实测
             需要 ~270px：190 曾把它们折进「更多」，推送规则入口从此看不见 -->
        <ProTable :table="table" row-key="id" :actions-width="270">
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

    <!-- 添加/编辑共用弹窗：平台类型只在添加时二选一（编辑锁定），凭据区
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
        <!-- 平台类型只在添加时可选：凭据形态绑定站点，创建后锁定不可改 -->
        <el-form-item :label="$t('nasub.site.formPlatform')" prop="platform">
          <el-radio-group v-model="form.platform" :disabled="!!form.id">
            <el-radio-button value="newapi_token">{{ $t('nasub.site.platformToken') }}</el-radio-button>
            <el-radio-button value="newapi_login">{{ $t('nasub.site.platformLogin') }}</el-radio-button>
          </el-radio-group>
          <div class="form-hint">{{ form.id ? $t('nasub.site.platformLockedHint') : $t('nasub.site.platformHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.site.formName')" prop="name">
          <el-input v-model="form.name" clearable :maxlength="64" :placeholder="$t('nasub.site.formNamePh')" />
        </el-form-item>
        <el-form-item :label="$t('nasub.site.formBaseUrl')" prop="baseUrl">
          <el-input v-model="form.baseUrl" clearable :placeholder="$t('nasub.site.baseUrlPh')" />
        </el-form-item>

        <!-- 凭据区随平台类型切换；编辑留空 = 保持原值 -->
        <template v-if="form.platform === 'newapi_token'">
          <el-form-item :label="$t('nasub.site.formToken')" prop="token">
            <el-input
              v-model="form.token"
              type="password"
              show-password
              clearable
              :placeholder="form.id ? $t('nasub.site.tokenKeepPh') : $t('nasub.site.tokenPh')"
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
              :placeholder="form.id ? $t('nasub.site.passwordKeepPh') : $t('nasub.site.passwordPh')"
            />
          </el-form-item>
        </template>
        <!-- 出口代理：本系统对站点的全部管理调用（推送/对账/日志同步）走它 -->
        <el-form-item :label="$t('nasub.site.formProxy')" prop="proxy">
          <el-input v-model="form.proxy" clearable :maxlength="255" :placeholder="$t('nasub.site.proxyPh')" />
          <div class="form-hint">{{ $t('nasub.site.proxyHint') }}</div>
        </el-form-item>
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
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'

import ProTable from '@/components/ProTable/index.vue'
import SiteRulesDialog from '@/components/nasub/SiteRulesDialog.vue'
import { useTable } from '@/composables'
import {
  listSites, addSite, updateSite, setSiteStatus, testSite, type SiteItem, type SitePlatform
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
  name: string; baseUrl: string; token: string; username: string; password: string; proxy: string
}>({
  visible: false, id: null, platform: 'newapi_token',
  name: '', baseUrl: '', token: '', username: '', password: '', proxy: ''
})

// 校验随编辑态变化：编辑时凭据可留空（保持原值）；平台类型已锁定，
// 凭据形态不会在编辑中切换
const rules = computed<FormRules>(() => {
  const credOptional = !!form.id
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
    r.token = credOptional
      ? []
      : [{ required: true, message: () => t('nasub.site.rules.tokenRequired'), trigger: 'blur' }]
  } else {
    r.username = credOptional
      ? []
      : [{ required: true, message: () => t('nasub.site.rules.usernameRequired'), trigger: 'blur' }]
    r.password = credOptional
      ? []
      : [{ required: true, message: () => t('nasub.site.rules.passwordRequired'), trigger: 'blur' }]
  }
  return r
})

function openAdd() {
  form.id = null
  form.platform = 'newapi_token'
  form.name = ''
  form.baseUrl = ''
  form.token = ''
  form.username = ''
  form.password = ''
  form.proxy = ''
  form.visible = true
  formRef.value?.clearValidate()
}

function openEdit(row: SiteItem) {
  form.id = row.id
  form.platform = row.platform
  form.name = row.name
  form.baseUrl = row.baseUrl
  form.token = ''
  form.username = ''
  form.password = ''
  form.proxy = row.proxy ?? ''
  form.visible = true
  formRef.value?.clearValidate()
}

async function submit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) return
  saving.value = true
  try {
    // 凭据留空不上送 = 保持原值（编辑态）；地址修剪尾斜杠与空白
    const data = {
      name: form.name.trim(),
      baseUrl: form.baseUrl.trim().replace(/\/+$/, ''),
      platform: form.platform,
      proxy: form.proxy.trim(),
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

// ---- 测试连接：走认证链后探测读渠道；失败由拦截器报后端固定文案 ----
async function testRow(row: SiteItem) {
  pendingRows.value.add(row.id)
  try {
    await testSite(row.id)
    ElMessage.success(t('nasub.site.testOk'))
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
</style>
