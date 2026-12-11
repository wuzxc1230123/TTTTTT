<template>
  <PageContainer>
    <ProTable :table="table" row-key="id">
      <template #search>
        <el-form-item :label="$t('admin.operLog.operator')">
          <el-input
            v-model="table.query.operName"
            :placeholder="$t('admin.operLog.operatorPlaceholder')"
            clearable
          />
        </el-form-item>
        <el-form-item :label="$t('admin.operLog.url')">
          <el-input
            v-model="table.query.operUrl"
            :placeholder="$t('admin.operLog.urlPlaceholder')"
            clearable
          />
        </el-form-item>
        <el-form-item :label="$t('admin.operLog.status')">
          <!-- 空 = 全部（清空即回全部），1 成功 / 2 失败 -->
          <el-select
            v-model="table.query.status"
            :placeholder="$t('admin.operLog.all')"
            clearable
            style="width: 110px"
          >
            <el-option :value="'1'" :label="$t('admin.operLog.success')" />
            <el-option :value="'2'" :label="$t('admin.operLog.failure')" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('admin.operLog.time')">
          <!-- 可空：不选即不筛时间。止端 +1s 收进选中的那一秒（后端左闭右开） -->
          <el-date-picker
            v-model="range"
            type="datetimerange"
            value-format="X"
            clearable
            :placeholder="$t('admin.operLog.all')"
          />
        </el-form-item>
      </template>

      <el-table-column
        :label="$t('admin.operLog.operator')"
        prop="operName"
        min-width="100"
        show-overflow-tooltip
      />
      <el-table-column label="Method" prop="requestMethod" min-width="90">
        <template #default="{ row }"><MethodTag :method="row.requestMethod" /></template>
      </el-table-column>
      <el-table-column
        :label="$t('admin.operLog.url')"
        prop="operUrl"
        min-width="240"
        show-overflow-tooltip
      />
      <el-table-column label="IP" prop="operIp" min-width="120" show-overflow-tooltip />
      <el-table-column :label="$t('admin.operLog.status')" prop="status" min-width="80">
        <template #default="{ row }">
          <el-tag :type="row.status === '1' ? 'success' : 'danger'" disable-transitions>
            {{ row.status === '1' ? $t('admin.operLog.success') : $t('admin.operLog.failure') }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column
        :label="$t('admin.operLog.latency')"
        prop="latencyTime"
        min-width="90"
        show-overflow-tooltip
      />
      <el-table-column :label="$t('admin.operLog.time')" prop="operTime" min-width="150">
        <template #default="{ row }">
          <DateCell :value="row.operTime" pattern="{y}-{m}-{d} {h}:{i}:{s}" />
        </template>
      </el-table-column>

      <template #actions="{ row }">
        <el-button link type="primary" @click="openDetail(row)">
          {{ $t('admin.operLog.detail') }}
        </el-button>
      </template>
    </ProTable>

    <!-- 只读详情：行内字段直接展示（operParam 上限 32KB、jsonResult 落库已截
         100 字符），不再开 :id 端点。长文本各自限高内部滚动，弹窗本体不撑屏。 -->
    <el-dialog v-model="detailVisible" :title="$t('admin.operLog.detailTitle')" width="680px">
      <el-descriptions v-if="detail" :column="2" border size="small">
        <el-descriptions-item :label="$t('admin.operLog.operator')">{{ detail.operName || '-' }}</el-descriptions-item>
        <el-descriptions-item label="IP">{{ detail.operIp || '-' }}</el-descriptions-item>
        <el-descriptions-item label="Method"><MethodTag :method="detail.requestMethod" /></el-descriptions-item>
        <el-descriptions-item :label="$t('admin.operLog.status')">
          {{ detail.status === '1' ? $t('admin.operLog.success') : $t('admin.operLog.failure') }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('admin.operLog.url')" :span="2">
          {{ detail.operUrl || '-' }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('admin.operLog.time')">
          {{ parseTime(detail.operTime) || '-' }}
        </el-descriptions-item>
        <el-descriptions-item :label="$t('admin.operLog.latency')">
          {{ detail.latencyTime || '-' }}
        </el-descriptions-item>
        <el-descriptions-item label="User-Agent" :span="2">
          {{ detail.userAgent || '-' }}
        </el-descriptions-item>
      </el-descriptions>
      <template v-if="detail">
        <p class="detail-caption">{{ $t('admin.operLog.param') }}</p>
        <pre class="detail-pre">{{ detail.operParam || $t('admin.operLog.empty') }}</pre>
        <p class="detail-caption">{{ $t('admin.operLog.result') }}</p>
        <pre class="detail-pre">{{ detail.jsonResult || $t('admin.operLog.empty') }}</pre>
      </template>
      <template #footer>
        <el-button type="primary" @click="detailVisible = false">
          {{ $t('common.dialogConfirm') }}
        </el-button>
      </template>
    </el-dialog>
  </PageContainer>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

import PageContainer from '@/components/PageContainer/index.vue'
import ProTable from '@/components/ProTable/index.vue'
import DateCell from '@/components/DateCell/index.vue'
import MethodTag from '@/components/MethodTag/index.vue'
import { useTable } from '@/composables'
import { parseTime } from '@/utils/costum'

import { listSysOperaLog } from '@/api/admin/sys-opera-log'
import type { SysOperaLog, SysOperaLogGetPageReq } from '@/types/admin'

// Must match the menu_name the backend serves, or keep-alive silently misses
defineOptions({ name: 'SysOperaLogManage' })

const table = useTable<SysOperaLog, SysOperaLogGetPageReq>({
  api: listSysOperaLog,
  idKey: 'id',
  defaultQuery: () => ({
    operName: undefined,
    operUrl: undefined,
    status: undefined,
    start: undefined,
    end: undefined
  })
})

// 时间范围不进 table.query（一对值），watch 成 start/end 两个秒值喂进去；
// 清空即撤窗。止端 +1s：后端窗口左闭右开，把选中的“止”秒收进来。
const range = ref<[number, number] | null>(null)
watch(range, (v) => {
  if (v && v.length === 2) {
    table.query.start = v[0]
    table.query.end = v[1] + 1
  } else {
    table.query.start = undefined
    table.query.end = undefined
  }
})

// 详情弹窗：行内数据直接展示，列表响应里已经带着全部字段
const detail = ref<SysOperaLog | null>(null)
const detailVisible = ref(false)
const openDetail = (row: SysOperaLog) => {
  detail.value = row
  detailVisible.value = true
}
</script>

<style scoped>
.detail-caption {
  margin: 14px 0 6px;
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-secondary);
}

.detail-pre {
  margin: 0;
  padding: 10px;
  max-height: 180px;
  overflow: auto;
  background: var(--el-fill-color-light);
  border-radius: 4px;
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
