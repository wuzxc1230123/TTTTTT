<template>
  <PageContainer>
    <!-- 公用查询条件：两张表（折扣信息 + 申请记录）读同一份筛选，
         站点在前、模板在后；状态只作用于申请记录。就这一条筛选、
         这一对 搜索/重置——两张表不再各有各的。 -->
    <el-card shadow="never" class="filter-card">
      <el-form :model="query" inline label-width="auto" class="shared-search" @submit.prevent="searchRun">
        <el-form-item :label="$t('nasub.channels.pool')">
          <el-select v-model="query.poolId" clearable class="filter-select" @change="searchRun">
            <el-option v-for="p in poolOptions" :key="p.id" :label="p.name" :value="p.id" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.channels.template')">
          <el-input
            v-model="query.name"
            clearable
            class="filter-input"
            @keyup.enter="searchRun"
            @clear="searchRun"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.rates.status')">
          <el-select v-model="query.status" clearable class="filter-select" @change="searchRun">
            <el-option :value="1" :label="$t('nasub.rates.pending')" />
            <el-option :value="2" :label="$t('nasub.rates.approved')" />
            <el-option :value="3" :label="$t('nasub.rates.rejected')" />
            <el-option :value="4" :label="$t('nasub.rates.voided')" />
          </el-select>
        </el-form-item>
        <el-form-item class="shared-actions">
          <el-button @click="resetRun">{{ $t('common.reset') }}</el-button>
          <el-button type="primary" native-type="submit" :loading="searching">
            {{ $t('common.search') }}
          </el-button>
        </el-form-item>
      </el-form>
    </el-card>

    <!-- 折扣信息：启用中的渠道所挂的模板一行一条——参考折扣是模板价，申请
         折扣是当前实际计价（最新通过的申请；没有就按参考折扣，账单同规则） -->
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <div class="section-title">{{ $t('nasub.rates.templatesTitle') }}</div>
        <ProTable :table="tplTable" row-key="templateId">
          <el-table-column :label="$t('nasub.channels.template')" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">{{ row.templateName || `#${row.templateId}` }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.channels.pool')" min-width="120">
            <template #default="{ row }">{{ row.poolName || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.enabledChannels')" prop="channels" width="110" />
          <el-table-column :label="$t('nasub.rates.refRate')" width="100">
            <template #default="{ row }">{{ rateText(row.refRate) }}</template>
          </el-table-column>
          <el-table-column :label="$t('nasub.rates.applyRate')" min-width="130">
            <template #default="{ row }">
              <!-- 生效折扣 ≠ 参考折扣 = 有通过的申请在计价；相等即无特殊折扣，
                   账单按参考折扣走（后端 EffectiveRates 同一规则） -->
              <span v-if="hasAppliedRate(row)" class="rate-applied">{{ rateText(row.rate) }}</span>
              <span v-else class="rate-ref">{{ $t('nasub.rates.followRef') }}</span>
              <el-tag v-if="row.pending" type="warning" size="small" disable-transitions class="pending-tag">
                {{ $t('nasub.rates.pending') }}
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
            <el-empty :description="$t('nasub.rates.emptyTemplates')" />
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.rates.applyHint') }}</el-alert>

    <!-- 申请记录：待审批/被驳回在这里可见，通过后体现到上表的申请折扣列 -->
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <div class="section-title">{{ $t('nasub.rates.recordsTitle') }}</div>
        <ProTable :table="table" row-key="id">
          <el-table-column label="#" prop="id" width="70" />
          <el-table-column :label="$t('nasub.channels.template')" prop="templateName" min-width="130" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.rates.affected')" prop="affectedChannels" min-width="90" />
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
          <el-table-column :label="$t('nasub.users.note')" prop="reason" min-width="150" show-overflow-tooltip />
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

    <!-- 发起申请：对某个模板申请折扣（名下挂该模板的全部渠道生效），提交
         后待管理员审批；通过后自下一张每日账单起按新折扣计价 -->
    <el-dialog v-model="apply.visible" :title="$t('nasub.rates.applyTitle')" width="440px" :close-on-click-modal="false">
      <el-form :model="apply.model" label-width="auto" @submit.prevent>
        <el-form-item :label="$t('nasub.channels.template')" required>
          <el-select v-model="apply.model.templateId" filterable class="tpl-select">
            <el-option v-for="tp in templateOptions" :key="tp.id" :value="tp.id" :label="tp.name" />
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
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import { useTable } from '@/composables'
import {
  listOwnRateApplies, listOwnRateTemplates, createRateApply, listPoolNames,
  type RateApplyView, type RateTemplateRow
} from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubPortalRateApplies' })

const { t } = useI18n()

// ── 公用查询条件（两张表同一份） ──────────────────────────────────
const query = reactive({ poolId: undefined as number | undefined, name: '', status: undefined as number | undefined })

// ── 折扣信息表：启用渠道的模板一行一条（服务端分页） ──────────────
const tplTable = useTable<RateTemplateRow>({
  api: q => listOwnRateTemplates({
    template_name: query.name || undefined,
    pool_id: query.poolId || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'templateId'
})

// 有通过的申请在计价：生效折扣不同于参考折扣（后端已按
// 「自己最新通过 > 总代家族 > 模板价 > 1」解析 rate）
const hasAppliedRate = (row: RateTemplateRow) => row.rate > 0 && row.rate !== row.refRate

/** 折扣展示：decimal(18,6) 读出的浮点截到 4 位，去掉尾零。 */
const rateText = (v?: number) => (v != null && v > 0 ? String(Math.round(v * 10000) / 10000) : '—')

// ── 我的申请记录（服务端分页） ────────────────────────────────────
const table = useTable<RateApplyView>({
  api: q => listOwnRateApplies({
    status: query.status || undefined,
    template_name: query.name || undefined,
    pool_id: query.poolId || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'id'
})

// 一次筛选带动两张表；状态筛不掉模板行（它没有状态），只是同一条条件。
const searching = computed(() => tplTable.loading || table.loading)
const searchRun = () => Promise.all([tplTable.search(), table.search()])
const resetRun = async() => {
  query.poolId = undefined
  query.name = ''
  query.status = undefined
  await searchRun()
}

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

// ── 发起申请（模板下拉 = 启用渠道在用的模板全集，打开弹窗时拉全量） ──
const apply = reactive({
  visible: false, loading: false,
  model: { templateId: undefined as number | undefined, rate: 1, reason: '' }
})
const applyReady = computed(() => apply.model.templateId != null && apply.model.rate > 0)

const templateOptions = ref<{ id: number; name: string }[]>([])

// 模板行上的「申请折扣」：模板预填好，少一步选择。表格分页后行外拉一次
// 全量（每页百条足够）作下拉；失败静默退化——拦截器已提示。
const openApply = async(row?: RateTemplateRow) => {
  apply.model = { templateId: row?.templateId, rate: 1, reason: '' }
  if (templateOptions.value.length === 0) {
    try {
      const res = await listOwnRateTemplates({ pageIndex: 1, pageSize: 100 })
      templateOptions.value = (res.data?.list ?? [])
        .map(r => ({ id: r.templateId, name: r.templateName || `#${r.templateId}` }))
    } catch {
      // interceptor 已提示；下拉留空
    }
  }
  apply.visible = true
}

const applyRun = async() => {
  if (apply.model.templateId == null) return
  apply.loading = true
  try {
    const res = await createRateApply({
      templateId: apply.model.templateId,
      rate: apply.model.rate,
      reason: apply.model.reason || undefined
    })
    ElMessage.success(t((res.data?.voided ?? 0) > 0 ? 'nasub.rates.applyReplacedOk' : 'nasub.rates.applyOk'))
    apply.visible = false
    await Promise.all([table.getList(), tplTable.getList()])
  } finally {
    apply.loading = false
  }
}

// 站点下拉：pool-names 接口一次全量；失败静默退化——拦截器已提示。
const poolOptions = ref<{ id: number; name: string }[]>([])
onMounted(async() => {
  try {
    const res = await listPoolNames()
    poolOptions.value = (res.data ?? []).map(p => ({ id: p.id, name: p.name }))
  } catch {
    // interceptor 已提示；下拉留空
  }
})

/** Timestamp to the minute — applied/reviewed times are minute precision. */
const fmtMinute = (v: number | string) => {
  if (!v) return ''
  const d = new Date(v)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
</script>

<style lang="scss" scoped>
.filter-card {
  margin-bottom: 12px;

  .shared-search {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;

    :deep(.el-form-item) { margin: 0; }

    .filter-select { width: 180px; }

    .filter-input { width: 220px; }

    .shared-actions { margin-left: auto; }
  }
}

.section-title {
  margin: 4px 0 12px;
  font-size: 15px;
  font-weight: 600;
}

.hint { margin-bottom: 12px; }

.tpl-select { width: 100%; }

.rate-applied { font-weight: 600; }

.rate-ref { color: var(--el-text-color-secondary); }

.pending-tag { margin-left: 6px; }

.form-hint {
  margin-top: 4px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
