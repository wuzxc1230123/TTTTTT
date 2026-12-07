<template>
  <el-dialog v-model="visible" :title="title" width="960px" top="6vh" append-to-body :close-on-click-modal="false" class="ga-dlg">
    <!-- 折扣直调弹窗（供应商管理页）：一个供应商在全部启用分组上的折扣
         全景。生效折扣与账单同规则（自己最新通过的申请 > 总代家族折扣 >
         分组折扣 > 1），来源列决定「恢复分组价」对哪些行有意义：来源是
         总代家族时作废自己的记录不改变家族折扣，该操作置灰并提示。设定
         即落一条管理员已通过记录，恢复即作废该组全部已通过记录——都只影
         响下一张账（记账时点冻结）。 -->
    <el-table v-loading="loading" :data="rows" size="small" row-key="groupId">
      <el-table-column :label="$t('nasub.userRates.group')" min-width="150">
        <template #default="{ row }">
          <div class="group-cell">
            <span>{{ row.groupName }}</span>
            <el-tag size="small" type="info" disable-transitions>{{ typeName(row.channelType) }}</el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.refRate')" width="90" align="center">
        <template #default="{ row }">{{ formatRate(row.refRate) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.effective')" width="150">
        <template #default="{ row }">
          <div class="group-cell">
            <span class="rate-strong">{{ formatRate(row.rate) }}</span>
            <el-tooltip :content="sourceTip(row)" :disabled="row.source !== 3" placement="top">
              <el-tag size="small" :type="sourceTag(row.source)" disable-transitions>{{ sourceText(row.source) }}</el-tag>
            </el-tooltip>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.pending')" width="110" align="center">
        <template #default="{ row }">
          <span v-if="row.pending">{{ formatRate(row.pendingRate ?? 0) }}</span>
          <span v-else>—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.noteCol')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">
          <span v-if="row.applyReason">{{ row.applyReason }}</span>
          <span v-else class="form-hint">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.userRates.actions')" width="200">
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
        <el-empty :description="$t('nasub.userRates.empty')" />
      </template>
    </el-table>
    <div class="form-hint hint-line">{{ $t('nasub.userRates.hint') }}</div>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import { channelTypeOf } from '@/constants/nasubChannelTypes'
import { getUserRates, setUserRate, resetUserRate, type UserRateGroupRow } from '@/api/nasub'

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

// ── 数据：目标用户在全部启用分组上的折扣全景 ─────────────────────────
const rows = ref<UserRateGroupRow[]>([])
const loading = ref(false)

const load = async() => {
  if (!props.user) return
  loading.value = true
  try {
    const res = await getUserRates(props.user.userId)
    rows.value = res.data ?? []
  } catch {
    rows.value = []
    ElMessage.error(t('nasub.userRates.loadFail'))
  } finally {
    loading.value = false
  }
}
watch(() => props.visible, v => { if (v) load() })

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
.group-cell {
  display: flex;
  align-items: center;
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

  .edit-rate {
    width: 150px;
  }

  .edit-note {
    width: 170px;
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
