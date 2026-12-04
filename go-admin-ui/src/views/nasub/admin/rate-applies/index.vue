<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="id" :actions-width="150">
          <template #search>
            <el-form-item :label="$t('nasub.users.username')">
              <el-input v-model="table.query.username" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.rates.group')">
              <el-select v-model="table.query.groupId" clearable class="status-select">
                <!-- 只显示启用中的分组（停用组视同未分组，无折扣可谈） -->
                <el-option v-for="g in enabledGroups" :key="g.id" :value="g.id" :label="g.name" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.rates.status')">
              <el-select v-model="table.query.status" clearable class="status-select">
                <el-option :value="1" :label="$t('nasub.rates.pending')" />
                <el-option :value="2" :label="$t('nasub.rates.approved')" />
                <el-option :value="3" :label="$t('nasub.rates.rejected')" />
                <el-option :value="4" :label="$t('nasub.rates.voided')" />
              </el-select>
            </el-form-item>
          </template>

          <el-table-column label="#" prop="id" width="70" />
          <el-table-column :label="$t('nasub.users.username')" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">{{ row.username }}（{{ row.nickName }}）</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.group')" min-width="150">
            <template #default="{ row }">
              <div class="group-cell">
                <span>{{ row.groupName || `#${row.channelGroupId}` }}</span>
                <el-tag size="small" type="info" disable-transitions>{{ typeName(row.channelType) }}</el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.affected')" prop="affectedChannels" min-width="90" />
          <el-table-column :label="$t('nasub.rates.applyRate')" width="90">
            <template #default="{ row }">{{ row.rate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.effective')" width="90">
            <template #default="{ row }">{{ row.effectiveRate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.status')" width="95">
            <template #default="{ row }">
              <el-tag :type="statusTag(row.status)" size="small" disable-transitions>{{ statusText(row.status) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.note')" prop="reason" min-width="140" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.time')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.createdAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.reviewedAt')" min-width="140">
            <template #default="{ row }">
              <span v-if="row.reviewedAt">{{ fmtMinute(row.reviewedAt * 1000) }}</span>
              <span v-else>—</span>
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <template v-if="row.status === 1">
              <el-button v-permisaction="['nasub:rates:review']" link type="primary" @click="reviewRow(row, true)">
                {{ $t('nasub.rates.approve') }}
              </el-button>
              <el-button v-permisaction="['nasub:rates:review']" link type="danger" @click="reviewRow(row, false)">
                {{ $t('nasub.rates.reject') }}
              </el-button>
            </template>
            <span v-else class="reviewed-hint">{{ row.reviewedByName || '—' }}</span>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.rates.reviewHint') }}</el-alert>

    <!-- proof 弹窗：审批动的是计价（下一张每日账单起生效），与结算同一道密码二次验证 -->
    <ProofDialog :proof="proof" @close="proof.visible = false" @confirm="proofRun" />
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onActivated, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import ProofDialog from '@/components/nasub/ProofDialog.vue'
import { useTable, useProof } from '@/composables'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import { listRateApplies, reviewRateApply, listChannelGroups, type RateApplyView, type ChannelGroupItem } from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubRateApplies' })

const { t } = useI18n()

const typeName = (id: number) => channelTypeOf(id)?.name ?? `#${id}`

// ── 分组清单（筛选下拉只列启用中的分组，名称映射以后端下发的 groupName 为准） ──
const groups = ref<ChannelGroupItem[]>([])
const enabledGroups = computed(() => groups.value.filter(g => g.enabled))

// ── The list（服务端分页；状态/分组/账号筛选） ─────────────────────
const table = useTable<RateApplyView, { username?: string; status?: number; groupId?: number }>({
  api: q => listRateApplies({
    username: q.username || undefined,
    status: q.status || undefined,
    group_id: q.groupId || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({ username: undefined, status: undefined, groupId: undefined })
})

const statusText = (status: number) => t(
  status === 2 ? 'nasub.rates.approved'
    : status === 3 ? 'nasub.rates.rejected'
      : status === 4 ? 'nasub.rates.voided'
        : 'nasub.rates.pending'
)
const statusTag = (status: number) => (
  status === 2 ? 'success'
    : status === 3 ? 'danger'
      : status === 4 ? 'info'
        : 'warning'
)

// ── 审批（proof：rate.review，会话窗口内复用） ─────────────────────
const review = reactive({ loading: false, id: 0, approve: false })
const { proof, withProof, proofRun } = useProof('rate.review')

const reviewRow = (row: RateApplyView, approve: boolean) => {
  review.id = row.id
  review.approve = approve
  withProof(async token => {
    review.loading = true
    try {
      await reviewRateApply(row.id, approve ? 'approve' : 'reject', token)
      ElMessage.success(t(approve ? 'nasub.rates.approveOk' : 'nasub.rates.rejectOk'))
      await table.getList()
    } finally {
      review.loading = false
    }
  })
}

/** Timestamp to the minute — applied/reviewed times are minute precision. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

// 分组清单只做筛选选项（行内分组名以后端下发为准，避免删组后的历史行错位）。
// 双钩子并投：onMounted 管首次直载（keep-alive include 名单就绪前组件不
// 被缓存，activated 不触发）；onActivated 管 keep-alive 缓存后从「渠道分组」
// 页启停分组再切回的重进——组件不重挂，只有 activated 能刷新启用分组。
// 首挂被缓存时两个钩子各来一次，GET 幂等可接受。
const loadGroups = async() => {
  try {
    const res = await listChannelGroups()
    groups.value = res.data ?? []
  } catch {
    groups.value = []
  }
}
onMounted(loadGroups)
onActivated(loadGroups)
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

.status-select { width: 140px; }

.group-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}

.reviewed-hint { color: var(--el-text-color-secondary); font-size: 12px; }
</style>
