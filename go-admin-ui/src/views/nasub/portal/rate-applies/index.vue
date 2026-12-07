<template>
  <PageContainer>
    <!-- 折扣信息：启用中的渠道分组一行一条（与名下渠道无关）——分组折扣
         是「渠道分组」页配置的口径价，生效折扣是当前实际计价（最新通过的申请；
         没有就按分组折扣，账单同规则） -->
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <div class="section-title">{{ $t('nasub.rates.groupsTitle') }}</div>
        <ProTable :table="grpTable" row-key="groupId">
          <el-table-column :label="$t('nasub.channelGroups.name')" min-width="150">
            <template #default="{ row }">
              <div class="group-cell">
                <span>{{ row.groupName }}</span>
                <el-tag size="small" type="info" disable-transitions>
                  {{ t(`nasub.templates.category.${typeOf(row.channelType).category}`) }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.refRate')" width="100">
            <template #default="{ row }">{{ rateText(row.refRate) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.effective')" min-width="130">
            <template #default="{ row }">
              <!-- 生效折扣 ≠ 分组折扣 = 有通过的申请在计价；相等即无特殊折扣，
                   账单按分组折扣走（后端 EffectiveRates 同一规则）。待审批标记
                   带上申请中的折扣数字，避免被误读成生效折扣本身在待审批 -->
              <span v-if="hasAppliedRate(row)" class="rate-applied">{{ rateText(row.rate) }}</span>
              <span v-else class="rate-ref">{{ $t('nasub.rates.followRef') }}</span>
              <el-tag v-if="row.pending" type="warning" size="small" disable-transitions class="pending-tag">
                {{ $t('nasub.rates.pending') }} {{ rateText(row.pendingRate) }}
              </el-tag>
            </template>
          </el-table-column>

          <template #actions="{ row }">
            <el-button
              v-permisaction="['nasub:rates:apply']"
              link
              type="primary"
              @click="openApply(row)"
            >{{ $t('nasub.rates.applyTitle') }}</el-button>
          </template>

          <template #empty>
            <el-empty :description="$t('nasub.rates.emptyGroups')" />
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.rates.applyHint') }}</el-alert>

    <!-- 申请记录：待审批/被驳回在这里可见，通过后体现到上表的申请折扣列。
         状态/分组筛选走 ProTable 的 search 槽（窄屏进抽屉；重置由内置键管），
         只作用于本表——折扣信息表没有申请状态可筛 -->
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <div class="section-title">{{ $t('nasub.rates.recordsTitle') }}</div>
        <ProTable :table="table" row-key="id">
          <template #search>
            <el-form-item :label="$t('nasub.rates.status')">
              <el-select v-model="table.query.status" clearable @change="refreshBoth">
                <el-option :value="1" :label="$t('nasub.rates.pending')" />
                <el-option :value="2" :label="$t('nasub.rates.approved')" />
                <el-option :value="3" :label="$t('nasub.rates.rejected')" />
                <el-option :value="4" :label="$t('nasub.rates.voided')" />
              </el-select>
            </el-form-item>
            <el-form-item :label="$t('nasub.rates.group')">
              <el-select v-model="table.query.groupId" clearable @change="refreshBoth">
                <el-option v-for="g in groupOptions" :key="g.id" :value="g.id" :label="g.name" />
              </el-select>
            </el-form-item>
          </template>
          <el-table-column label="#" prop="id" width="70" />
          <el-table-column :label="$t('nasub.rates.group')" min-width="130">
            <template #default="{ row }">{{ row.groupName || `#${row.channelGroupId}` }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.applyRate')" width="100">
            <template #default="{ row }">{{ row.rate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.effective')" width="100">
            <template #default="{ row }">{{ row.effectiveRate }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.status')" width="95">
            <template #default="{ row }">
              <el-tag :type="statusTag(row.status)" size="small" disable-transitions>{{ statusText(row.status) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.note')" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">
              <div>{{ row.reason || '—' }}</div>
              <!-- 审批备注：驳回理由 / 分组调价作废 / 管理员撤销的原因 -->
              <div v-if="row.reviewNote" class="review-note">{{ $t('nasub.rates.reviewNotePrefix') }}{{ row.reviewNote }}</div>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.time')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.createdAt * 1000) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.reviewedAt')" min-width="140">
            <template #default="{ row }">
              <span v-if="row.reviewedAt">{{ fmtMinute(row.reviewedAt * 1000) }}</span>
              <span v-else>—</span>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty :description="$t('nasub.rates.emptyHint')" />
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <!-- 发起申请：对某个启用中的渠道分组申请折扣（无需名下渠道绑定该分组；
         通过后名下绑定该分组的渠道按新折扣计价，现在没有就是暂不生效），
         提交后待管理员审批；通过后自下一张每日账单起按新折扣计价 -->
    <el-dialog v-model="apply.visible" :title="$t('nasub.rates.applyTitle')" width="440px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
      <el-form :model="apply.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.rates.group')" required>
          <el-select v-model="apply.model.channelGroupId" filterable class="tpl-select">
            <el-option v-for="g in groupOptions" :key="g.id" :value="g.id" :label="g.name" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.rates.applyRate')" required>
          <el-input-number v-model="apply.model.rate" :min="0.0001" :max="1000" :precision="4" :step="0.1" />
          <div class="form-hint">{{ $t('nasub.rates.applyRateHint') }}</div>
        </el-form-item>
        <el-form-item :label="$t('nasub.users.note')">
          <el-input v-model="apply.model.reason" type="textarea" maxlength="200" show-word-limit />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="apply.visible = false">{{ $t('common.dialogCancel') }}</el-button>
        <el-button type="primary" :loading="apply.loading" :disabled="!applyReady" @click="applyRun">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { computed, onActivated, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import { fmtMinute } from '@/utils/format'
import { CHANNEL_TYPE_CATALOG, channelTypeOf } from '@/constants/nasubChannelTypes'
import { rateApplyStatusKey, rateApplyStatusTag } from '@/constants/rateApplyStatus'
import {
  listOwnRateApplies, listOwnRateGroups, createRateApply,
  type RateApplyView, type RateGroupRow
} from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubPortalRateApplies' })

const { t } = useI18n()

// 类型分类：目录一次映射（未知类型显示 #号）。
const typeOf = (id: number) => channelTypeOf(id) ?? CHANNEL_TYPE_CATALOG[0]

// ── 折扣信息表：启用中的渠道分组一行一条（全量返回，与名下渠道无关）。
// 首挂由 useTable immediate 加载；keep-alive 缓存后从「渠道分组」页启停分
// 组再切回时组件不重挂，由下方 onActivated 重查——让折扣视图跟上最新的
// 启用分组。
const grpTable = useTable<RateGroupRow>({
  api: q => listOwnRateGroups({ pageIndex: q.pageIndex, pageSize: q.pageSize }),
  idKey: 'groupId'
})

// 分组下拉/筛选选项 = 折扣信息表里的启用分组（启用分组全集）
const groupOptions = computed(() => grpTable.rows.map(r => ({ id: r.groupId, name: r.groupName })))

// 有通过的申请在计价：生效折扣不同于分组折扣（后端已按
// 「自己最新通过 > 总代家族 > 分组折扣」解析 rate）
const hasAppliedRate = (row: RateGroupRow) => row.rate > 0 && row.rate !== row.refRate

/** 折扣展示：decimal(18,6) 读出的浮点截到 4 位，去掉尾零。 */
const rateText = (v?: number) => (v != null && v > 0 ? String(Math.round(v * 10000) / 10000) : '—')

// ── 我的申请记录（服务端分页；状态/分组筛选在 search 槽，重置走内置键） ──
const table = useTable<RateApplyView, { status?: number; groupId?: number }>({
  api: q => listOwnRateApplies({
    status: q.status || undefined,
    group_id: q.groupId || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id',
  defaultQuery: () => ({ status: undefined, groupId: undefined })
})

// keep-alive 重进（首挂不被缓存时 activated 不触发，首载交 immediate）：
// 折扣视图 + 申请记录都按最新启用分组重查。
onActivated(() => {
  void grpTable.getList()
  void table.getList()
})

// 筛选下拉变化时折扣视图也补一拍（申请中的分组可能有新通过/作废的折扣）
const refreshBoth = () => {
  void grpTable.getList()
  void table.search()
}

const statusText = (status: number) => t(rateApplyStatusKey(status))
const statusTag = (status: number) => rateApplyStatusTag(status)

// ── 发起申请（分组下拉 = 名下绑定的启用分组全集，打开弹窗时从折扣表取） ──
const apply = reactive({
  visible: false, loading: false,
  model: { channelGroupId: undefined as number | undefined, rate: 1, reason: '' }
})
const applyReady = computed(() => apply.model.channelGroupId != null && apply.model.rate > 0)

// 分组行上的「申请折扣」：分组预填好，少一步选择。
const openApply = (row?: RateGroupRow) => {
  apply.model = { channelGroupId: row?.groupId, rate: 1, reason: '' }
  apply.visible = true
}

const applyRun = async() => {
  if (apply.model.channelGroupId == null) return
  apply.loading = true
  try {
    const res = await createRateApply({
      channelGroupId: apply.model.channelGroupId,
      rate: apply.model.rate,
      reason: apply.model.reason || undefined
    })
    ElMessage.success(t((res.data?.voided ?? 0) > 0 ? 'nasub.rates.applyReplacedOk' : 'nasub.rates.applyOk'))
    apply.visible = false
    await Promise.all([table.getList(), grpTable.getList()])
  } finally {
    apply.loading = false
  }
}

</script>

<style lang="scss" scoped>
// 两张表的节标题：字号对齐正文层级（.form-header 同规格 14px），加粗即可
.section-title {
  margin: 4px 0 12px;
  color: var(--ga-text-1);
  font-size: 14px;
  font-weight: 600;
}

.hint { margin-bottom: 12px; }

.group-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.tpl-select { width: 100%; }

.rate-applied { font-weight: 600; }

.rate-ref { color: var(--el-text-color-secondary); }

.pending-tag { margin-left: 6px; }

.form-hint {
  margin-top: 4px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.review-note {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.4;
}
</style>
