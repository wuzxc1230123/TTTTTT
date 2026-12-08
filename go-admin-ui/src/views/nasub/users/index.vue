<template>
  <PageContainer>
    <el-row :gutter="16">
      <el-col :span="24" :xs="24">
        <ProTable :table="table" row-key="userId" :actions-width="240">
          <template #search>
            <el-form-item :label="$t('nasub.users.username')">
              <el-input v-model="table.query.username" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.users.nickName')">
              <el-input v-model="table.query.nickName" clearable />
            </el-form-item>
            <el-form-item :label="$t('nasub.users.level')">
              <el-select v-model="table.query.level" clearable class="level-select">
                <el-option :value="1" :label="$t('nasub.users.level1')" />
                <el-option :value="2" :label="$t('nasub.users.level2')" />
                <el-option :value="3" :label="$t('nasub.users.level3')" />
              </el-select>
            </el-form-item>
            <!-- 状态筛选：默认只看正常账号（停用的换"停用"或清空看全部） -->
            <el-form-item :label="$t('nasub.users.statusCol')">
              <el-select v-model="table.query.status" clearable :placeholder="$t('nasub.users.statusAll')" class="level-select">
                <el-option value="2" :label="$t('nasub.users.statusNormal')" />
                <el-option value="1" :label="$t('nasub.users.statusDisable')" />
              </el-select>
            </el-form-item>
          </template>

          <template #toolbar>
            <el-button
              v-permisaction="['nasub:users:supplier']"
              type="primary"
              @click="openDialog(form, null)"
            >{{ $t('nasub.users.createTitle') }}</el-button>
          </template>

          <el-table-column :label="$t('nasub.users.username')" prop="username" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.nickName')" prop="nickName" min-width="120" show-overflow-tooltip />
          <el-table-column :label="$t('nasub.users.level')" min-width="120">
            <template #default="{ row }">
              <el-tag :type="levelTag(row.level)" size="small" disable-transitions>{{ levelText(row.level) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.channels')" prop="channels" min-width="90" />
          <!-- 总消耗 = 名下渠道的用量读数合计（美元，含软删——用量仍欠着），
               与对账单「全周期已用」同源；总代行是家族合计 -->
          <el-table-column :label="$t('nasub.users.usedCol')" min-width="110">
            <template #default="{ row }">{{ Number(row.usedUsd ?? 0).toFixed(5) }}</template>
          </el-table-column>
          <!-- 启停：翻 sys_user.status——框架登录按 status='2' 过滤，停用即登录
               被拒；旧 JWT 由后端 ActiveGuard 兜住。确认后调用，失败自动回弹 -->
          <el-table-column :label="$t('nasub.users.statusCol')" width="80">
            <template #default="{ row }">
              <el-switch
                v-permisaction="['nasub:users:status']"
                :model-value="row.status === '2'"
                :before-change="() => toggleSupplierStatus(row)"
              />
            </template>
          </el-table-column>
          <el-table-column :label="$t('nasub.users.madeAt')" min-width="140">
            <template #default="{ row }">{{ fmtMinute(row.madeAt * 1000) }}</template>
          </el-table-column>

          <template #actions="{ row }">
            <!-- 渠道管理：弹窗看该供应商名下的上号批次（主表，总代由后端按
                 家族展开，与行的家族合计同口径）；点标识进子表渠道明细 -->
            <el-button link type="primary" @click="openDialog(sup, row)">
              {{ $t('nasub.users.channelManage') }}
            </el-button>
            <!-- 折扣：弹窗看该供应商在全部启用分组上的生效折扣，并可直接设
                 定/恢复分组价（管理员直调，动的是下一张账的计价）。子供应商
                 不显示：计价与折扣是总代/供应商层的事，子账号用量归结到其
                 总代结算（level 3） -->
            <el-button
              v-if="row.level !== 3"
              v-permisaction="['nasub:users:rates']"
              link
              type="primary"
              @click="openDialog(rates, row)"
            >{{ $t('nasub.users.rates') }}</el-button>
            <!-- 修改：昵称/密码/类型（含子供应商——其昵称与密码也可在此纠正） -->
            <el-button
              v-permisaction="['nasub:users:update']"
              link
              type="primary"
              @click="openDialog(form, row)"
            >{{ $t('common.edit') }}</el-button>
            <!-- 登记结账/结账记录：子供应商不显示（用量归结到其总代，家族
                 同一本账——收付款动作在总代/供应商行做）；此前子供应商也有
                 入口，账单勾自己名下的批次，现按子账号口径收掉 -->
            <el-button
              v-if="row.level !== 3"
              v-permisaction="['nasub:users:settle']"
              link
              type="primary"
              @click="openDialog(settle, row)"
            >{{ $t('nasub.users.settle') }}</el-button>
            <el-button
              v-if="row.level !== 3"
              v-permisaction="['nasub:users:settle']"
              link
              type="primary"
              @click="openDialog(payments, row)"
            >{{ $t('nasub.users.payments') }}</el-button>
          </template>
        </ProTable>
      </el-col>
    </el-row>

    <el-alert type="info" :closable="false" class="hint">{{ $t('nasub.users.makeHint') }}</el-alert>
    <!-- 新建 / 修改供应商（表单与提交在 SupplierFormDialog；子供应商只改昵称与密码） -->
    <SupplierFormDialog v-model:visible="form.visible" :supplier="form.row" @saved="table.getList" />

    <!-- 登记结账（两步：勾选未结算的批次账单 → 确认汇率与支付金额；状态与
         两张明细弹窗都在 SupplierSettleDialog，登记成功由它通知刷新列表） -->
    <SupplierSettleDialog v-model:visible="settle.visible" :supplier="settle.row" @settled="table.getList" />

    <!-- 结账记录（该供应商的全部流水，时间过滤 + 分页；流水 → 结账明细 →
         账单渠道消耗明细三级都在 SupplierPaymentsDialog） -->
    <SupplierPaymentsDialog v-model:visible="payments.visible" :supplier="payments.row" />

    <!-- 名下批次弹窗（渠道管理）：与渠道管理页同一个主表面板
         （SuppliesPanel），数据按该供应商 user_id 收窄（总代含家族） -->
    <SupplierSuppliesDialog v-model:visible="sup.visible" :supplier="sup.row" />

    <!-- 折扣弹窗：该供应商在全部启用分组上的生效折扣 + 直调（设定/恢复分组价） -->
    <UserRatesDialog v-model:visible="rates.visible" :user="rates.row" />
  </PageContainer>
</template>

<script setup lang="ts">
import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import SupplierFormDialog from '@/components/nasub/SupplierFormDialog.vue'
import SupplierSettleDialog from '@/components/nasub/SupplierSettleDialog.vue'
import SupplierPaymentsDialog from '@/components/nasub/SupplierPaymentsDialog.vue'
import SupplierSuppliesDialog from '@/components/nasub/SupplierSuppliesDialog.vue'
import UserRatesDialog from '@/components/nasub/UserRatesDialog.vue'
import { useTable } from '@/composables'
import { fmtMinute } from '@/utils/format'
import { supplierLevelKey, supplierLevelTag } from '@/constants/nasubStatusMaps'
import { listSuppliers, setSupplierStatus, type SupplierView } from '@/api/nasub'
// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'NaSubUsers' })

const { t } = useI18n()

// ── The list（服务端分页；账号/昵称模糊匹配 + 类型/状态筛选，默认只看正常）──
const table = useTable<SupplierView, { username?: string; nickName?: string; level?: number; status?: string }>({
  api: q => listSuppliers({
    username: q.username || undefined,
    nick_name: q.nickName || undefined,
    level: q.level || undefined,
    status: q.status || undefined,
    pageIndex: q.pageIndex, pageSize: q.pageSize
  }),
  idKey: 'userId',
  defaultQuery: () => ({ username: undefined, nickName: undefined, level: undefined, status: '2' })
})

// ── 供应商类型：1 供应商 / 2 总代 / 3 子供应商（0 = 旧数据按供应商读）──
// 映射本体在 constants/nasubStatusMaps（数值→含义契约集中可查）。
const levelText = (level: number) => t(supplierLevelKey(level))
const levelTag = (level: number) => supplierLevelTag(level)

// ── 账号启停：翻 sys_user.status——框架登录按 status='2' 过滤，停用即登录
//    被拒；旧 JWT 由后端 ActiveGuard 兜住。before-change 里确认后调用，
//    resolve 才翻开关；失败/取消自动回弹（停自己由后端拒绝，文案见报错）。
const toggleSupplierStatus = async(row: SupplierView) => {
  const enable = row.status !== '2'
  const verb = enable ? t('nasub.users.statusEnable') : t('nasub.users.statusDisable')
  try {
    await ElMessageBox.confirm(
      t('nasub.users.statusConfirm', { name: row.username, verb }),
      verb, { type: 'warning' }
    )
  } catch {
    return false
  }
  try {
    await setSupplierStatus(row.userId, enable)
    ElMessage.success(enable ? t('nasub.users.statusOn') : t('nasub.users.statusOff'))
    table.getList()
    return true
  } catch {
    return false
  }
}

// ── 弹窗开关：每张弹窗的表单、取数与明细都在它自己的组件里，页面只记
//    「开没开、对着哪一行」，打开 = 交出目标行再开窗 ───────────────────
const dialogWith = () => reactive<{ visible: boolean; row: SupplierView | null }>({ visible: false, row: null })
const form = dialogWith()
const settle = dialogWith()
const payments = dialogWith()
const sup = dialogWith()
const rates = dialogWith()

/** 打开一张面向某行的弹窗；row 传空 = 新建（表单弹窗的口径）。 */
const openDialog = (dialog: ReturnType<typeof dialogWith>, row: SupplierView | null) => {
  dialog.row = row
  dialog.visible = true
}
</script>

<style lang="scss" scoped>
.hint { margin-bottom: 12px; }

// 类型筛选下拉与子供应商行的「由总代代结」提示
.level-select { width: 140px; }
</style>
