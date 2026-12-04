<template>
  <div class="supplies-panel">
    <!-- 主表视图：一次提交一行，渠道名称列 = 子表回传的实际名称；
         金额三列 = 名下渠道（含软删）的汇总。筛选/工具栏与站点管理页同款
         （ProTable 的 search/toolbar 槽）。 -->
    <ProTable :table="table">
      <template #search>
        <el-form-item :label="$t('nasub.supplies.channelName')">
          <el-input
            v-model="table.query.label"
            clearable
            :placeholder="$t('nasub.supplies.labelPh')"
            @keyup.enter="table.search()"
            @clear="table.search()"
          />
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colType')">
          <el-select v-model="table.query.type" clearable :placeholder="$t('nasub.portal.filterType')" @change="table.search()">
            <el-option v-for="tp in typeOptions" :key="tp.value" :label="tp.label" :value="tp.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('nasub.portal.colStatus')">
          <el-select v-model="table.query.status" class="status-select" @change="table.search()">
            <el-option :label="$t('nasub.channels.enabled')" :value="1" />
            <el-option :label="$t('nasub.channels.disabled')" :value="2" />
            <el-option :label="$t('nasub.channels.allStatus')" :value="0" />
          </el-select>
        </el-form-item>
      </template>

      <template #toolbar>
        <el-button :loading="table.loading" @click="refresh">
          {{ $t('nasub.portal.refresh') }}
        </el-button>
      </template>

      <el-table-column :label="$t('nasub.supplies.channelName')" min-width="190">
        <template #default="{ row }">
          <!-- allowDetail=false（工作台）时名称不可点，只留汇总信息 -->
          <el-link
            v-if="allowDetail"
            type="primary"
            :underline="false"
            @click="openDetail(row)"
          >
            {{ firstName(row) }}<span v-if="(row.names || []).length > 1" class="more-count">
              {{ $t('nasub.supplies.andMore', { n: (row.names || []).length - 1 }) }}
            </span>
          </el-link>
          <span v-else>
            {{ firstName(row) }}<span v-if="(row.names || []).length > 1" class="more-count">
              {{ $t('nasub.supplies.andMore', { n: (row.names || []).length - 1 }) }}
            </span>
          </span>
          <div class="sub-line">{{ row.label }} · #{{ row.id }} · {{ modeLabel(row.mode) }}</div>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.colType')" min-width="100">
        <template #default="{ row }">
          <el-tag type="info" size="small" disable-transitions>{{ typeName(row.type) }}</el-tag>
        </template>
      </el-table-column>
      <!-- 金额三列 = 主表的已用（子表消耗实时汇总）/已结（落库列）/待结（= 已用 − 已结）；
           5 位小数与渠道消耗列同口径 -->
      <el-table-column :label="$t('nasub.channels.supplyUsed')" min-width="110">
        <template #default="{ row }">${{ Number(row.used ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.supplySettled')" min-width="110">
        <template #default="{ row }">${{ Number(row.settlement ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.supplyPending')" min-width="110">
        <template #default="{ row }">${{ Number(row.pending ?? 0).toFixed(5) }}</template>
      </el-table-column>
      <!-- 批次状态（主表意图）：只读面（失联渠道页）退为标签；可操作面
           是启停开关——先改主表，子表渠道由推送服务级联收敛（CAP 意图先行） -->
      <el-table-column :label="$t('nasub.portal.colStatus')" min-width="90">
        <template #default="{ row }">
          <StatusTag
            v-if="readonly"
            :label-key="row.status === 1 ? 'nasub.channels.enabled' : 'nasub.channels.disabled'"
            :tag="row.status === 1 ? 'success' : 'info'"
          />
          <el-switch
            v-else
            v-model="row.status"
            :active-value="1"
            :inactive-value="2"
            :disabled="toggling"
            @change="onToggle(row, $event)"
          />
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.portal.createdAt')" min-width="150">
        <template #default="{ row }">
          <span v-if="row.created_time">{{ formatTime(row.created_time) }}</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column :label="$t('nasub.channels.owner')" min-width="120">
        <template #default="{ row }">{{ row.owner?.username || row.owner?.admin_username || '—' }}</template>
      </el-table-column>
      <!-- 操作：测试 = 随机选该批次的一个渠道/站点开测试弹窗；
           修改 = 批次修改弹窗（与上号同款表单：改主表 + 重新匹配 + 三态推送）。
           只读面（失联渠道页）整列不渲染 -->
      <el-table-column v-if="!readonly" :label="$t('nasub.channels.testActions')" width="130">
        <template #default="{ row }">
          <el-button
            link
            type="primary"
            size="small"
            :loading="testingIds.has(row.id)"
            @click="openBatchTest(row)"
          >{{ $t('nasub.channels.test') }}</el-button>
          <el-button link type="primary" size="small" @click="openEdit(row)">
            {{ $t('nasub.channels.keyAction') }}
          </el-button>
        </template>
      </el-table-column>
    </ProTable>

    <!-- 批次修改弹窗：与上号同一张表单，改主表 + 重新匹配 + 子表三态同步
         （只读面不挂） -->
    <SupplyEditDialog v-if="!readonly" v-model:visible="edit.visible" :supply="edit.supply" @changed="refresh" />

    <!-- 批次明细弹窗：子表渠道（分页查询，操作只有测试）；点渠道名称进入。
         工作台（allowDetail=false）不挂——只看汇总，不允许点进明细；
         失联渠道页（readonly）挂只读形态：明细里同样没有操作 -->
    <SupplyDetailDialog
      v-if="allowDetail"
      v-model:visible="detail.visible"
      :supply="detail.supply"
      :readonly="readonly"
      @changed="refresh"
    />

    <!-- 批次测试弹窗：随机选中的渠道（经 New API 真实链路） -->
    <ChannelTestDialog v-model:visible="test.visible" :channel="test.channel" />
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'

import ProTable from '@/components/ProTable/index.vue'
import StatusTag from '@/components/nasub/StatusTag.vue'
import SupplyEditDialog from '@/components/nasub/SupplyEditDialog.vue'
import SupplyDetailDialog from '@/components/nasub/SupplyDetailDialog.vue'
import ChannelTestDialog from '@/components/nasub/ChannelTestDialog.vue'
import { useTable } from '@/composables'
import { ElMessage } from 'element-plus'
import { channelTypeOf, CHANNEL_TYPE_CATALOG } from '@/constants/nasubChannelTypes'
import {
  listSupplies, listChannels, setSupplyStatus,
  type SupplyRow, type ChannelItem
} from '@/api/nasub'

/**
 * 管理端「上号」页（/nasub/admin/channels）——主表视图：一次上号提交一行
 * （上传主表 nasub_supply + 子表渠道汇总），点标识在弹窗里看并管理该批次
 * 的渠道（子表）。工作台「我的渠道」（/nasub/portal/channels）与供应商
 * 管理页「渠道管理」弹窗（SupplierSuppliesDialog）复用本面板：前者数据由
 * 后端按 Caller 可见集划定（供应商=自己/家族），后者传 userId 收窄到单个
 * 供应商。失联渠道页（/nasub/admin/lost-channels）也复用：lostOnly 收窄
 * 到未收敛批次 + readonly 整面只读（明细只读）。两侧同一套列/筛选逻辑，
 * 不另起一份实现。
 */
const route = useRoute()
const { t } = useI18n()

/** 弹窗复用时按供应商收窄；不传 = 管理端全量（后端按调用者可见集兜底）。
 *  allowDetail=false（工作台）：渠道名称不可点、不挂子表明细弹窗——只看
 *  主表汇总；测试/修改/启停不受影响。lostOnly=true（失联渠道页）：列表收
 *  窄到「存在主表/子表/远端未收敛渠道」的批次（后端 lost 参数）。readonly
 *  （与 lostOnly 同页）：主表整面只读——状态退为标签、无测试/修改，明细
 *  弹窗同样只读。 */
const props = withDefaults(defineProps<{
  userId?: number
  allowDetail?: boolean
  lostOnly?: boolean
  readonly?: boolean
}>(), {
  userId: undefined,
  allowDetail: true,
  lostOnly: false,
  readonly: false
})

const typeName = (id: number) => channelTypeOf(id).name
const formatTime = (sec?: number) => (sec ? new Date(sec * 1000).toLocaleString() : '—')

/** 渠道名称列：子表回传的实际名称（多条取第一条 + 「等 N 条」）。 */
const firstName = (row: SupplyRow) => (row.names || [])[0] || '—'

const modeLabel = (mode: string) =>
  mode === 'multi_to_single' ? t('nasub.upload.tabBatch') : t('nasub.upload.tabSingle')

// 分类筛选项：全量类型目录（提交时记录的类型号都在其中）
const typeOptions = CHANNEL_TYPE_CATALOG.map(ct => ({ value: ct.id, label: ct.name }))

const table = useTable<SupplyRow, { label?: string; type?: number; status?: number }>({
  api: async q => {
    const res = await listSupplies({
      user_id: props.userId || undefined,
      label: q.label, type: q.type, status: q.status || undefined,
      lost: props.lostOnly || undefined,
      pageIndex: q.pageIndex, pageSize: q.pageSize
    })
    return res
  },
  idKey: 'id',
  defaultQuery: () => ({
    // 上号结果卡「去渠道管理」带回的批次标识（keyword）落在标识搜索上
    label: (route.query.keyword as string) || undefined, type: undefined, status: 0
  })
})

function refresh() {
  void table.getList()
}

// ---- 批次明细弹窗 ----
const detail = reactive<{ visible: boolean; supply: SupplyRow | null }>({ visible: false, supply: null })

function openDetail(row: SupplyRow) {
  detail.supply = row
  detail.visible = true
}

// ---- 批次修改弹窗（改主表 + 重新匹配 + 三态推送） ----
const edit = reactive<{ visible: boolean; supply: SupplyRow | null }>({ visible: false, supply: null })

function openEdit(row: SupplyRow) {
  edit.supply = row
  edit.visible = true
}

// ---- 批次测试：随机选该批次的一个渠道（随机站点）开测试弹窗 ----
const testingIds = ref(new Set<number>())
const test = ref<{ visible: boolean; channel: ChannelItem | null }>({ visible: false, channel: null })

async function openBatchTest(row: SupplyRow) {
  testingIds.value.add(row.id)
  testingIds.value = new Set(testingIds.value)
  try {
    const res = await listChannels({ supply_id: row.id, pageIndex: 1, pageSize: 100 })
    const targets = (((res.data as unknown as { list?: ChannelItem[] }).list) ?? [])
      .filter(r => r.newapi_channel_id > 0)
    if (targets.length === 0) {
      ElMessage.warning(t('nasub.supplies.testEmpty'))
      return
    }
    // 随机选站点：批次里的渠道分布在各命中站点，抽一枚即可代表这批配置
    const pick = targets[Math.floor(Math.random() * targets.length)]
    test.value = { visible: true, channel: pick }
  } finally {
    testingIds.value.delete(row.id)
    testingIds.value = new Set(testingIds.value)
  }
}

// ---- 批次启停（主表意图先行，子表渠道由 worker 级联收敛） ----
const toggling = ref(false)

function onToggle(row: SupplyRow, on: unknown) {
  return toggleStatus(row, on)
}

async function toggleStatus(row: SupplyRow, on: unknown) {
  const enable = Number(on) === 1
  toggling.value = true
  try {
    const res = await setSupplyStatus(row.id, enable ? 1 : 2)
    const n = (res.data as unknown as { channels?: number })?.channels ?? '?'
    ElMessage.success(t(enable ? 'nasub.supplies.enableOk' : 'nasub.supplies.disableOk', { n }))
  } catch(e) {
    // 回滚开关，不留在错位状态
    row.status = enable ? 2 : 1
    throw e
  } finally {
    toggling.value = false
    refresh()
  }
}
</script>

<style lang="scss" scoped>
.sub-line {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.more-count {
  margin-left: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.muted { color: var(--el-text-color-secondary); }

// 状态筛选下拉
.status-select { width: 130px; }
</style>
