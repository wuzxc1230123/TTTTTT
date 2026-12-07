<template>
  <el-dialog v-model="visible" :title="title" width="960px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg ga-dlg--sm">
    <!-- 折扣直调弹窗（供应商管理页）：一个供应商在启用分组上的折扣全景，
         服务端分页 + 渠道分组筛选。生效折扣与账单同规则（自己最新通过的
         申请 > 总代家族折扣 > 分组折扣 > 1），来源列决定「恢复分组价」对
         哪些行有意义：来源是总代家族时作废自己的记录不改变家族折扣，该
         操作置灰并提示。设定即落一条管理员已通过记录，恢复即作废该组全
         部已通过记录——都只影响下一张账（记账时点冻结）。 -->
    <!-- 筛选：渠道分组（下拉只列启用中的分组，与行集同口径；选了组
         pageIndex 归一并重查） -->
    <div class="filter-bar">
      <span class="filter-label">{{ $t('nasub.userRates.group') }}</span>
      <el-select
        v-model="groupId"
        clearable
        filterable
        :placeholder="$t('nasub.channels.allStatus')"
        class="group-select"
        @change="onFilterChange"
      >
        <el-option v-for="g in enabledGroups" :key="g.id" :label="g.name" :value="g.id" />
      </el-select>
    </div>

    <!-- 列宽按 960 窄窗定死（min 合计 ≈ 弹窗体宽）：折扣/待审批这类短值
         列留足呼吸感又不被统一大窗拉出大片空档；渠道分组列 220 保证
         长组名 + 类型标签不换行 -->
    <el-table v-loading="loading" :data="rows" size="small" row-key="groupId">
      <el-table-column :label="$t('nasub.userRates.group')" min-width="220">
        <template #default="{ row }">
          <div class="group-cell">
            <span>{{ row.groupName }}</span>
            <el-tag size="small" type="info" disable-transitions>{{ typeName(row.channelType) }}</el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.refRate')" width="95" align="center">
        <template #default="{ row }">{{ formatRate(row.refRate) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.effective')" width="180">
        <template #default="{ row }">
          <div class="group-cell">
            <span class="rate-strong">{{ formatRate(row.rate) }}</span>
            <el-tooltip :content="sourceTip(row)" :disabled="row.source !== 3" placement="top">
              <el-tag size="small" :type="sourceTag(row.source)" disable-transitions>{{ sourceText(row.source) }}</el-tag>
            </el-tooltip>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.pending')" width="90" align="center">
        <template #default="{ row }">
          <span v-if="row.pending">{{ formatRate(row.pendingRate ?? 0) }}</span>
          <span v-else>—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.noteCol')" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">
          <span v-if="row.applyReason">{{ row.applyReason }}</span>
          <span v-else class="form-hint">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.actions')" width="190" fixed="right">
        <template #default="{ row }">
          <!-- 行内编辑：设定折扣 = 折扣值 + 备注（可选）→ 落管理员已通过记录 -->
          <template v-if="editing && editing.groupId === row.groupId">
            <div class="edit-box">
              <el-input-number v-model="editing.rate" :min="0.0001" :max="1000" :precision="4" :step="0.1" size="small" class="edit-rate" />
              <el-input v-model="editing.note" size="small" maxlength="200" :placeholder="$t('nasub.userRates.notePh')" class="edit-note" />
              <div class="edit-btns">
                <el-button type="primary" size="small" :loading="saving" @click="saveEdit(row)">
                  {{ $t('nasub.userRates.save') }}
                </el-button>
                <el-button size="small" @click="editing = null">{{ $t('nasub.userRates.cancel') }}</el-button>
              </div>
            </div>
          </template>
          <template v-else>
            <el-button v-permisaction="['nasub:users:rates']" link type="primary" @click="openEdit(row)">
              {{ $t('nasub.userRates.set') }}
            </el-button>
            <el-tooltip :content="$t('nasub.userRates.familyTip')" :disabled="row.source !== 3" placement="top">
              <span class="reset-wrap">
                <el-button
                  v-permisaction="['nasub:users:rates']"
                  link
                  type="warning"
                  :disabled="row.source === 3"
                  @click="resetRow(row)"
                >{{ $t('nasub.userRates.reset') }}</el-button>
              </span>
            </el-tooltip>
          </template>
        </template>
      </el-table-column>
      <template #empty>
        <el-empty :description="groupId ? $t('nasub.portal.emptyFiltered') : $t('nasub.userRates.empty')" />
      </template>
    </el-table>

    <!-- 服务端分页：折扣按用户 + 分组取本页行；换页清掉进行中的行内编辑 -->
    <Pagination
      v-model:page="pageIndex"
      :limit="pageSize"
      :total="total"
      :auto-scroll="false"
      layout="total, prev, pager, next"
      @pagination="onPageChange"
    />

    <div class="form-hint hint-line">{{ $t('nasub.userRates.hint') }}</div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import Pagination from '@/components/Pagination/index.vue'
import { channelTypeOf } from '@/constants/nasubChannelTypes'
import {
  getUserRates, setUserRate, resetUserRate, listChannelGroups,
  type UserRateGroupRow, type ChannelGroupItem
} from '@/api/nasub'

/** 折扣弹窗的目标用户（供应商管理页行）。 */
export interface UserRatesTarget {
  userId: number
  username: string
  nickName: string
}

const props = defineProps<{ visible: boolean; user: UserRatesTarget | null }>()
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const { t } = useI18n()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
  if (!v) editing.value = null
})

const title = computed(() =>
  props.user
    ? t('nasub.userRates.title', { name: `${props.user.username}（${props.user.nickName}）` })
    : t('nasub.userRates.titlePlain')
)

const typeName = (id: number) => channelTypeOf(id)?.name ?? `#${id}`
const formatRate = (v: number) => String(Number((v ?? 0).toFixed(4)))

// ── 数据：目标用户在启用分组上的折扣全景（服务端分页 + 分组筛选） ──
// 分组下拉用全量分组清单（分组数 ≤ 渠道类型数，一页拉足），只列启用中
// 的分组——与行集同口径；首次打开拉一次，之后复用。
const groups = ref<ChannelGroupItem[]>([])
const enabledGroups = computed(() => groups.value.filter(g => g.enabled))
const groupId = ref<number | undefined>(undefined)

const rows = ref<UserRateGroupRow[]>([])
const loading = ref(false)
const pageIndex = ref(1)
const pageSize = 10
const total = ref(0)

const load = async() => {
  if (!props.user) return
  loading.value = true
  try {
    const res = await getUserRates(props.user.userId, {
      pageIndex: pageIndex.value, pageSize, groupId: groupId.value || undefined
    })
    rows.value = res.data?.list ?? []
    total.value = res.data?.count ?? 0
  } catch {
    rows.value = []
    total.value = 0
    ElMessage.error(t('nasub.userRates.loadFail'))
  } finally {
    loading.value = false
  }
}

const loadGroups = async() => {
  if (groups.value.length > 0) return
  try {
    const res = await listChannelGroups()
    groups.value = res.data ?? []
  } catch { /* 拦截器已报错：下拉留空，不挡列表 */ }
}

// 筛选变化：页码归一重查；翻页/换筛选都清掉进行中的行内编辑（行不在
// 本页时编辑框随行消失，残留状态会在回到该页时以旧值复现）
const onFilterChange = () => {
  editing.value = null
  pageIndex.value = 1
  void load()
}

const onPageChange = () => {
  editing.value = null
  void load()
}

watch(() => props.visible, v => {
  if (v) {
    pageIndex.value = 1
    void loadGroups()
    void load()
  }
})

// ── 来源标签：生效折扣的来路决定「恢复分组价」的可用性 ───────────────
const sourceText = (s: number) => t(
  s === 1 ? 'nasub.userRates.srcApply'
    : s === 2 ? 'nasub.userRates.srcAdmin'
      : s === 3 ? 'nasub.userRates.srcFamily'
        : 'nasub.userRates.srcGroup'
)
const sourceTag = (s: number) => (
  s === 1 ? 'primary'
    : s === 2 ? 'warning'
      : s === 3 ? 'danger'
        : 'info'
)
const sourceTip = (row: UserRateGroupRow) => (row.source === 3 ? t('nasub.userRates.familyTip') : '')

// ── 行内编辑：设定折扣（一次只编辑一行） ─────────────────────────────
const editing = ref<{ groupId: number; rate: number; note: string } | null>(null)
const saving = ref(false)

const openEdit = (row: UserRateGroupRow) => {
  editing.value = { groupId: row.groupId, rate: row.rate > 0 && row.source !== 0 ? row.rate : row.refRate || 1, note: '' }
}

const saveEdit = async(row: UserRateGroupRow) => {
  if (!props.user || !editing.value) return
  if (!editing.value.rate || editing.value.rate <= 0) {
    ElMessage.error(t('nasub.userRates.rateInvalid'))
    return
  }
  saving.value = true
  try {
    await setUserRate(props.user.userId, { groupId: row.groupId, rate: editing.value.rate, note: editing.value.note || undefined })
    ElMessage.success(t('nasub.userRates.setOk'))
    editing.value = null
    await load()
  } finally {
    saving.value = false
  }
}

// ── 恢复分组价：作废该组全部已通过记录，回落分组折扣 ─────────────────
const resetRow = async(row: UserRateGroupRow) => {
  if (!props.user) return
  try {
    await ElMessageBox.confirm(t('nasub.userRates.resetConfirm', { name: row.groupName }), t('nasub.userRates.reset'), {
      type: 'warning',
      confirmButtonClass: 'el-button--danger'
    })
  } catch {
    return
  }
  try {
    await resetUserRate(props.user.userId, row.groupId)
    ElMessage.success(t('nasub.userRates.resetOk'))
    await load()
  } catch {
    // 错误已由请求层提示
  }
}
</script>

<style lang="scss" scoped>
// 分组筛选条：与弹窗内表格同宽的一条，下拉 220 够放分组名 + 类型
.filter-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;

  .filter-label {
    color: var(--el-text-color-regular);
    font-size: 13px;
  }

  .group-select {
    width: 220px;
  }
}

.group-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

.rate-strong {
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.form-hint {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.hint-line {
  margin-top: 10px;
  line-height: 1.5;
}

.edit-box {
  display: flex;
  flex-direction: column;
  gap: 4px;

  // 随操作列宽自适应（190px 列 − 单元格内边距），不再定死像素宽
  .edit-rate,
  .edit-note {
    width: 100%;
  }

  .edit-btns {
    display: flex;
    gap: 6px;
  }
}

.reset-wrap {
  margin-left: 10px;
}
</style>
