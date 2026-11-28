<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id" :actions-width="260">
          <template #search>
            <el-form-item :label="$t('nasub.pools.name')">
              <el-input v-model="table.query.name" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.pools.enabled')">
              <el-select v-model="table.query.all" clearable>
                <el-option :label="$t('nasub.pools.enabledOnly')" value="enabled" />
                <el-option :label="$t('nasub.pools.disabledOnly')" value="disabled" />
                <el-option :label="$t('nasub.pools.allPools')" value="all" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button
              v-permisaction="['nasub:pools:add']"
              type="primary"
              @click="openCreate"
            >{{ $t('common.add') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.pools.name')" prop="name" min-width="100" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.pools.dialect')" min-width="90">
            <template #default="{ row }">
              <el-tag :type="row.dialect === 'newapi' || !row.dialect ? 'primary' : 'warning'" disable-transitions>
                {{ dialectLabel(row.dialect) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.pools.baseUrl')" prop="base_url" min-width="100" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.pools.pat')" min-width="130">
            <template #default="{ row }">
              <div class="cred-stack">
                <el-tag v-if="row.pat_set" type="success" disable-transitions>{{ $t('nasub.pools.patSet') }}</el-tag>
                <!-- 登录凭据接入：该站点渠道的禁用/删除受远端平台管控 -->
                <el-tag v-if="row.login_mode" size="small" type="warning" disable-transitions class="managed-tag">
                  {{ $t('nasub.pools.loginModeTag') }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.pools.enabled')" min-width="100">
            <template #default="{ row }">
              <el-switch
                :model-value="row.accept_new"
                :disabled="testing || toggling"
                @change="toggleAccept(row, $event as boolean)"
              />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.pools.status')" min-width="100">
            <template #default="{ row }">
              <el-tag v-if="!row.reason" type="success" disable-transitions>{{ $t('nasub.pools.available') }}</el-tag>
              <el-tooltip v-else :content="row.reason" placement="top">
                <el-tag type="danger" disable-transitions>{{ row.reason.slice(0, 18) }}</el-tag>
              </el-tooltip>
            </template>
          </el-table-column>
          <template #actions="{ row }">
            <el-button link type="primary" @click="openTest(row)">{{ $t('nasub.pools.test') }}</el-button>
            <el-button link type="primary" @click="openEdit(row)">{{ $t('common.edit') }}</el-button>
            <!-- 模板入口收敛到站点行：菜单已隐藏，模板管理在这里的弹窗完成 -->
            <el-button link type="primary" @click="openTemplates(row)">{{ $t('nasub.pools.templates') }}</el-button>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 表单（新建/修改） -->
    <el-dialog
      v-model="form.visible"
      :title="form.id ? $t('nasub.pools.editTitle') : $t('nasub.pools.addTitle')"
      width="560px"
      :close-on-click-modal="false"
    >
      <el-form :model="form.model" label-width="auto">
        <el-form-item :label="$t('nasub.pools.dialect')" required>
          <!-- 仅一种方言时折叠为 tag：当前只有 newapi，选择能力保留、视觉降级 -->
          <el-select v-if="dialects.length > 1" v-model="form.model.dialect" style="width: 100%">
            <el-option v-for="d in dialects" :key="d.id" :label="d.label" :value="d.id" />
          </el-select>
          <el-tag v-else type="info" disable-transitions>{{ dialectLabel(form.model.dialect) }}</el-tag>
          <div class="form-hint">{{ selectedDialectNote }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.pools.name')" required>
          <el-input v-model="form.model.name" maxlength="40" />
        </el-form-item>
        <el-form-item :label="$t('nasub.pools.baseUrl')" required>
          <el-input v-model="form.model.base_url" placeholder="http://newapi:3000" />
          <!-- 改地址改为保存时弹确认（原底部复选框易被忽略），见 save() -->
        </el-form-item>
        <!-- 登录凭据（统一）：所有方言均为 账号密码 登录流 -->
        <el-form-item :label="$t('nasub.pools.loginUser')" :required="!form.id">
          <el-input v-model="form.model.patUser" autocomplete="username" />
        </el-form-item>
        <el-form-item :label="$t('nasub.pools.loginPass')" :required="!form.id">
          <el-input v-model="form.model.patPass" type="password" show-password autocomplete="new-password" :placeholder="$t('nasub.pools.unchanged')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="saving" @click="save">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 测试连接：分步结果 -->
    <el-dialog v-model="test.visible" :title="$t('nasub.pools.test')" width="520px">
      <el-steps :active="test.steps.filter(s => s.ok).length" align-center class="test-steps">
        <el-step v-for="(s, i) in test.steps" :key="i" :title="s.name" :status="s.ok ? 'success' : 'error'" />
      </el-steps>
      <ul class="test-detail">
        <li v-for="(s, i) in test.steps" :key="i">
          <el-icon :color="s.ok ? 'var(--el-color-success)' : 'var(--el-color-danger)'">
            <component :is="s.ok ? CircleCheckFilled : CircleCloseFilled" />
          </el-icon>
          {{ s.name }}<template v-if="s.message">：{{ s.message }}</template>
        </li>
      </ul>
      <template #footer>
        <el-button type="primary" @click="test.visible = false">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- proof 弹窗（保存/开关前）：会话窗口内复用，见 composables/useProof -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />

    <!-- 渠道模板：本站点模板的就地管理（列表/新建/启停/删除全在弹窗里）。
         v-if 每次打开重建面板——换站点即换过滤，状态不串。 -->
    <el-dialog
      v-model="tpl.visible"
      :title="$t('nasub.pools.templatesOf', { pool: tpl.poolName })"
      width="960px"
      top="6vh"
      :close-on-click-modal="false"
    >
      <TemplatesPanel v-if="tpl.visible" :pool-id="tpl.poolId" />
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CircleCheckFilled, CircleCloseFilled } from '@element-plus/icons-vue'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import TemplatesPanel from '@/components/nasub/TemplatesPanel.vue'
import { useTable, useProof } from '@/composables'
import {
  listPools, listPoolDialects, getPool, addPool, updatePool, testPool,
  type PoolView, type PoolControl, type PoolTestStep, type PoolDialect
} from '@/api/nasub'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubPools' })

const { t } = useI18n()

const testing = ref(false)
const saving = ref(false)

// ── The list（默认仅启用，all 切换） ─────────────────────────────
const table = useTable<PoolView, { name?: string; all?: string }>({
  api: listPools,
  idKey: 'id',
  defaultQuery: () => ({ name: undefined, all: 'enabled' })
})

// ── proof（pool.save）：会话窗口内复用，连续开关/保存只输一次密码 ──
const { proof, withProof, proofRun } = useProof('pool.save')

// ── 方言清单（后端注册表下发，前端不写死类型） ──────────────────
const dialects = ref<PoolDialect[]>([])

const loadDialects = async() => {
  try {
    const res = await listPoolDialects()
    dialects.value = res.data as unknown as PoolDialect[]
  } catch {
    dialects.value = []
  }
}
loadDialects()

const selectedDialectNote = computed(() =>
  dialects.value.find(d => d.id === form.model.dialect)?.note || '')

const dialectLabel = (id?: string) =>
  dialects.value.find(d => d.id === (id || 'newapi'))?.label || id || 'NewAPI'

// ── 表单 ──────────────────────────────────────────────────────────
const form = reactive({ visible: false, id: 0, model: blank() })

function blank(): PoolControl & { patUser: string; patPass: string } {
  return { name: '', base_url: '', pat: '', dialect: 'newapi', confirm_address_change: false, patUser: '', patPass: '' }
}

const openCreate = () => {
  form.id = 0
  form.model = blank()
  form.visible = true
}

const openEdit = async(row: PoolView) => {
  const res = await getPool(row.id)
  form.id = row.id
  form.model = {
    ...blank(),
    name: res.data.name,
    base_url: res.data.base_url,
    dialect: res.data.dialect || 'newapi'
  }
  form.visible = true
}

const addressChanged = computed(() => {
  const saved = table.rows.find(r => r.id === form.id)
  return !!saved && form.model.base_url.replace(/\/$/, '') !== saved.base_url.replace(/\/$/, '')
})

const save = () => withProof(async token => {
  // 改地址先当面确认（原表单底部复选框太容易漏看，保存被拒才知道）：
  // 取消则留在表单，确认后带上 confirm_address_change 再提交
  if (form.id && addressChanged.value) {
    try {
      await ElMessageBox.confirm(t('nasub.pools.addressConfirm'), {
        confirmButtonText: t('common.dialogConfirm'),
        cancelButtonText: t('common.dialogCancel'),
        type: 'warning'
      })
    } catch {
      return
    }
  }
  // 凭据不回显（库里是密文），留空 = 保持现有凭据；但只填其一会被静默
  // 忽略——当面拦下，避免误以为改成功了
  if ((form.model.patUser || form.model.patPass) && !(form.model.patUser && form.model.patPass)) {
    ElMessage.warning(t('nasub.pools.credHalf'))
    return
  }
  saving.value = true
  try {
    const model = { ...form.model }
    model.confirm_address_change = form.id > 0 && addressChanged.value
    // 登录凭据（统一账号密码）：两框都填 → user:pass；编辑时留空 → 保持现有凭据
    model.pat = model.patUser && model.patPass
      ? `${model.patUser}:${model.patPass}`
      : ''
    if (form.id) {
      await updatePool(form.id, model, token)
    } else {
      await addPool(model, token)
    }
    ElMessage.success(form.id ? t('common.editSuccess') : t('common.addSuccess'))
    form.visible = false
    await table.getList()
  } finally {
    saving.value = false
  }
})

// ── 启用/禁用（先过 proof；期间禁用开关，失败/取消都回读不错位） ──
const toggling = ref(false)

const toggleAccept = (row: PoolView, acceptNew: boolean) => withProof(async token => {
  toggling.value = true
  try {
    await updatePool(row.id, { name: row.name, accept_new: acceptNew, base_url: row.base_url, pat: '' }, token)
    ElMessage.success(acceptNew ? t('nasub.pools.enableOk') : t('nasub.pools.disableOk'))
  } finally {
    toggling.value = false
    await table.getList()
  }
})

// ── 测试连接 ──────────────────────────────────────────────────────
const test = reactive<{ visible: boolean; steps: PoolTestStep[] }>({ visible: false, steps: [] })

// ── 渠道模板就地管理（模板菜单已隐藏，入口在这里的弹窗） ──────────
const tpl = reactive({ visible: false, poolId: 0, poolName: '' })
const openTemplates = (row: PoolView) => {
  tpl.poolId = row.id
  tpl.poolName = row.name
  tpl.visible = true
}

const openTest = async(row: PoolView) => {
  testing.value = true
  try {
    const res = await testPool({ id: row.id, name: row.name, base_url: row.base_url, pat: '' })
    test.steps = (res.data as unknown as { steps: PoolTestStep[] }).steps
    test.visible = true
    await table.getList()
  } finally {
    testing.value = false
  }
}
</script>

<style lang="scss" scoped>

.cred-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
}

.managed-tag { cursor: help; }
.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.4; }
.test-steps { margin-bottom: 12px; }
.test-detail {
  list-style: none; padding: 0; margin: 0;
  li { display: flex; align-items: center; gap: 6px; padding: 4px 0; }
}
</style>
