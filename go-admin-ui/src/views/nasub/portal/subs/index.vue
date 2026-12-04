<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="userId" :actions-width="130">
          <template #search>
            <el-form-item :label="$t('nasub.users.username')">
              <el-input v-model="table.query.username" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.users.nickName')">
              <el-input v-model="table.query.nickName" clearable />
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button
              v-permisaction="['nasub:subs:manage']"
              type="primary"
              @click="openCreate"
            >{{ $t('nasub.subs.createTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.users.username')" prop="username" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.nickName')" prop="nickName" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.madeAt')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.channels')" prop="channels" min-width="90" />
          <!-- 已用/已结/待结与总代结算弹窗同口径：水位按本总代的结账行 -->
          <el-table-column :label="$t('nasub.users.used')" min-width="110">
            <template #default="{ row }">{{ Number(row.used ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.settlement')" min-width="110">
            <template #default="{ row }">{{ Number(row.settlement ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.pending')" min-width="110">
            <template #default="{ row }">{{ Number(row.pending ?? 0).toFixed(5) }}</template>
          </el-table-column>

          <template #actions="{ row }">
            <!-- 渠道：弹窗看该子供应商名下的全部渠道（后端按 user_id 收窄，
                 总代只能看到自己家族内的——范围由 Caller 划定） -->
            <el-button link type="primary" @click="openChannels(row)">
              {{ $t('nasub.subs.viewChannels') }}
            </el-button>
            <!-- 修改：改名/重置密码（仅名下子供应商；类型不可改） -->
            <el-button
              v-permisaction="['nasub:subs:manage']"
              link
              type="primary"
              @click="openEdit(row)"
            >{{ $t('common.edit') }}</el-button>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.subs.familyHint') }}</el-alert>

    <!-- 创建子供应商：建号（工作台角色，归属本总代）+ level=3 档案一步完成 -->
    <el-dialog v-model="make.visible" :title="$t('nasub.subs.createTitle')" width="440px" :close-on-click-modal="false">
      <el-form :model="make.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.username')" required>
          <el-input v-model="make.model.username" maxlength="64" />
        </el-form-item>
        <el-form-item :label="$t('nasub.proof.password')" required>
          <el-input v-model="make.model.password" type="password" show-password maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="make.model.nickName" maxlength="128" />
        </el-form-item>
        <div class="form-hint">{{ $t('nasub.subs.createHint') }}</div>
      </el-form>
      <template #footer>
        <el-button @click="make.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="make.loading" :disabled="!makeReady" @click="makeRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 修改子供应商：改名 + 可选重置密码；归属与类型（level 3）不可在此改 -->
    <el-dialog v-model="edit.visible" :title="$t('common.edit')" width="440px" :close-on-click-modal="false">
      <el-form :model="edit.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.users.username')">
          <el-input :model-value="edit.model.username" disabled />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.nickName')" required>
          <el-input v-model="edit.model.nickName" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('nasub.users.newPwd')">
          <el-input v-model="edit.model.password" type="password" show-password maxlength="128" :placeholder="$t('nasub.users.newPwdHint')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="edit.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="edit.loading" :disabled="!editReady" @click="editRun">{{ $t('common.dialogConfirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- 名下渠道弹窗：布局参考「渠道模板」弹窗——ProTable 搜索面板（名称/
         类型/站点/状态，重置/搜索同款交互）+ 表格 + 服务端分页（前往 X 页）；
         顶部统计卡（总数/消耗随过滤，列表接口的 usage 汇总）。只读，无行操作 -->
    <el-dialog v-model="chans.visible" :title="chansTitle" width="1080px" top="8vh">
      <ChannelsStats
        :count="chansUsage?.count ?? chansTable.rows.length"
        :used-dollar="chansUsage?.used_dollar ?? 0"
        :stale="chansUsage?.stale"
        :loading="chansTable.loading"
      />
      <ProTable :table="chansTable" row-key="id">
        <template #search>
          <el-form-item :label="$t('nasub.templates.name')">
            <el-input v-model="chansTable.query.name" clearable />
          </el-form-item>
          <el-form-item :label="$t('nasub.portal.colType')">
            <el-select v-model="chansTable.query.type" clearable>
              <el-option v-for="tp in chanTypes" :key="tp.value" :label="tp.label" :value="tp.value" />
            </el-select>
          </el-form-item>
          <el-form-item :label="$t('nasub.channels.pool')">
            <el-select v-model="chansTable.query.poolId" clearable>
              <el-option v-for="p in chanPools" :key="p.id" :label="p.name" :value="p.id" />
            </el-select>
          </el-form-item>
          <el-form-item :label="$t('nasub.portal.colStatus')">
            <el-select v-model="chansTable.query.status">
              <el-option :label="$t('nasub.channels.enabled')" :value="1" />
              <el-option :label="$t('nasub.channels.disabled')" :value="2" />
              <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
            </el-select>
          </el-form-item>
        </template>

        <el-table-column :label="$t('nasub.channels.name')" min-width="200" show-overflow-tooltip>
          <template #default="{ row }">
            <div>{{ row.name }}</div>
            <div v-if="row.label" class="chans-label">{{ row.label }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.colType')" min-width="100">
          <template #default="{ row }">
            <el-tag type="info" size="small" disable-transitions>{{ typeName(row.type) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.channels.pool')" min-width="110">
          <template #default="{ row }">{{ row.pool_name || (row.pool_id ? '#' + row.pool_id : '—') }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.colModels')" min-width="180" show-overflow-tooltip>
          <template #default="{ row }">{{ row.models || '—' }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.colStatus')" min-width="90">
          <template #default="{ row }">
            <el-tag :type="row.status === 1 ? 'success' : 'info'" size="small" disable-transitions>
              {{ $t(row.status === 1 ? 'nasub.channels.enabled' : 'nasub.channels.disabled') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('nasub.channels.usedQuota')" min-width="100">
          <template #default="{ row }">${{ Number(row.used_dollar ?? 0).toFixed(5) }}</template>
        </el-table-column>
        <el-table-column :label="$t('nasub.portal.createdAt')" min-width="150">
          <template #default="{ row }">
            <span v-if="row.created_time">{{ new Date(row.created_time * 1000).toLocaleString() }}</span>
            <span v-else>—</span>
          </template>
        </el-table-column>
      </ProTable>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import ChannelsStats from '@/components/nasub/ChannelsStats.vue'
import { useTable } from '@/composables'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import { listSubSuppliers, createSubSupplier, updateSubSupplier, listChannels, listChannelTypes, listPoolNames, type ChannelItem, type ChannelsPage, type ChannelsUsageSummary, type ChannelTypeView, type SupplierView } from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubPortalSubs' })

const { t } = useI18n()

// ── The list（服务端分页；账号/昵称模糊匹配） ──────────────────────
const table = useTable<SupplierView, { username?: string; nickName?: string }>({
  api: q => listSubSuppliers({
    username: q.username || undefined,
    nick_name: q.nickName || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'userId',
  defaultQuery: () => ({ username: undefined, nickName: undefined })
})

// ── 创建子供应商（建号+档案一步；免 proof，与管理员建供应商同） ─────
const make = reactive({
  visible: false, loading: false,
  model: { username: '', password: '', nickName: '' }
})
const makeReady = computed(() =>
  make.model.username.trim().length >= 3 &&
  make.model.password.length >= 6 &&
  make.model.nickName.trim() !== '')

const openCreate = () => {
  make.model = { username: '', password: '', nickName: '' }
  make.visible = true
}

const makeRun = async() => {
  make.loading = true
  try {
    await createSubSupplier({
      username: make.model.username.trim(),
      password: make.model.password,
      nickName: make.model.nickName.trim()
    })
    ElMessage.success(t('common.addSuccess'))
    make.visible = false
    await table.getList()
  } finally {
    make.loading = false
  }
}

// ── 修改子供应商（改名/重置密码；密码空 = 不改） ────────────────────
const edit = reactive({
  visible: false, loading: false,
  model: { id: 0, username: '', nickName: '', password: '' }
})
const editReady = computed(() =>
  edit.model.nickName.trim() !== '' &&
  (edit.model.password === '' || edit.model.password.length >= 6))

const openEdit = (row: SupplierView) => {
  edit.model = { id: row.userId, username: row.username, nickName: row.nickName, password: '' }
  edit.visible = true
}

const editRun = async() => {
  edit.loading = true
  try {
    await updateSubSupplier(edit.model.id, {
      nickName: edit.model.nickName.trim(),
      password: edit.model.password || undefined
    })
    ElMessage.success(t('common.editSuccess'))
    edit.visible = false
    await table.getList()
  } finally {
    edit.loading = false
  }
}

// ── 名下渠道弹窗：布局参考「渠道模板」弹窗（ProTable 搜索面板 + 服务端
//    分页）；按该子供应商 user_id 收窄（后端把供应商的过滤限制在家族内）──
const typeName = (id: number) => channelTypeOf(id).name

const chans = reactive({ visible: false, who: { userId: 0, username: '' } })
const chansTitle = computed(() => t('nasub.subs.channelsOf', { name: chans.who.username }))

// 统计卡（总数/消耗随当前过滤，快照口径；stale = 汇总读失败显示「暂不可用」）
const chansUsage = ref<ChannelsUsageSummary | null>(null)
let chansUsageSeq = 0

const chansTable = useTable<ChannelItem, { name?: string; type?: number; poolId?: number; status?: number }>({
  api: async q => {
    const seq = ++chansUsageSeq
    const res = await listChannels({
      user_id: chans.who.userId,
      name: q.name || undefined,
      type: q.type, pool_id: q.poolId, status: q.status,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    // usage 只有最后一次请求能写（筛选与翻页交叠时，过期响应不压新数字）
    if (seq === chansUsageSeq) {
      const page = (res.data ?? {}) as ChannelsPage
      chansUsage.value = page.usage ?? null
    }
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({ name: undefined, type: undefined, poolId: undefined, status: 0 })
})

// 过滤选项（类型/站点）与渠道页同源；首次打开时各拉一次
const chanTypes = ref<{ value: number; label: string }[]>([])
const chanPools = ref<{ id: number; name: string }[]>([])

const loadChansOptions = async() => {
  const [typesRes, poolsRes] = await Promise.all([
    chanTypes.value.length ? null : listChannelTypes().catch(() => null),
    chanPools.value.length ? null : listPoolNames().catch(() => null)
  ])
  if (typesRes) {
    const rows = (typesRes as unknown as { data: ChannelTypeView[] }).data ?? []
    const seen = new Map<number, string>()
    for (const tp of rows) if (!seen.has(tp.type)) seen.set(tp.type, typeName(tp.type))
    chanTypes.value = [...seen.entries()].map(([value, label]) => ({ value, label }))
  }
  if (poolsRes) {
    chanPools.value = ((poolsRes as unknown as { data: { id: number; name: string }[] }).data) ?? []
  }
}

const openChannels = (row: SupplierView) => {
  chans.who = { userId: row.userId, username: row.username }
  chansUsage.value = null
  chans.visible = true
  void loadChansOptions()
  // resetQuery：清掉上一次打开残留的过滤、回到第一页再查（user_id 在 api
  // 闭包里随 who 更新，不在 query 里，重置不影响归属人）
  void chansTable.resetQuery()
}

/** Timestamp to the minute -- the list's 成为子供应商 column. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.form-hint { color: var(--el-text-color-secondary); font-size: 12px; line-height: 1.5; }

.chans-label {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
