<template>
  <!-- 上传回执弹窗：推送是异步的——本弹窗只说「受理了什么、排了哪些渠
       道任务」，渠道在各站点陆续建成不是这里能看到的（本页仅上传）。回放
       （replayed）如实说明「同幂等键重复提交，返回的是已有提交」，不报成
       「提交了 0 个渠道」。被排除的站点逐条点名原因，不让「规则未启用」
       这类信息被吞掉。 -->
  <el-dialog
    v-model="visible"
    :title="result.replayed ? $t('nasub.uploadKeys.replayTitle') : $t('nasub.uploadKeys.resultTitle')"
    width="480px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <template v-if="result.replayed">
      <div class="result-line">
        {{ $t('nasub.uploadKeys.replayBody', { label: result.label, keys: result.keyCount, tasks: result.tasks }) }}
      </div>
      <div class="result-line">{{ $t('nasub.uploadKeys.replayHint') }}</div>
    </template>
    <template v-else>
      <div class="result-line">
        {{ $t('nasub.uploadKeys.resultSummary', { label: result.label, keys: result.keyCount, tasks: result.tasks }) }}
      </div>
      <div v-if="result.matches.length > 0" class="result-matches">
        <div class="result-section-title">{{ $t('nasub.uploadKeys.matchTitle', { sites: result.matches.length }) }}</div>
        <div v-for="m in result.matches" :key="m.siteId" class="result-match-row">
          <span class="result-match-name">{{ m.siteName }}</span>
          <span class="result-match-meta">
            <!-- 分组不展示（推送规则的上游分组，运营概念）；只说模型数与聚批 -->
            {{ $t('nasub.uploadKeys.matchMeta', { models: m.models, keys: m.keys, split: m.split }) }}
          </span>
        </div>
      </div>
      <div v-if="result.skipped.length > 0" class="result-skipped">
        <div class="result-section-title skipped-title">
          {{ $t('nasub.uploadKeys.skipTitle', { sites: result.skipped.length }) }}
        </div>
        <div v-for="s in result.skipped" :key="s.siteId" class="result-skip-row">
          <span class="result-match-name">{{ s.siteName }}</span>
          <span class="result-match-meta">{{ s.reason }}</span>
        </div>
      </div>
      <div class="result-line">{{ $t('nasub.uploadKeys.asyncHint') }}</div>
    </template>

    <template #footer>
      <el-button type="primary" @click="visible = false">{{ $t('common.dialogConfirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import type { SupplyKeyCreateResult } from '@/api/nasub'

/**
 * 上传密钥回执弹窗（UploadKeysPanel 调用）：只读展示，状态由调用方持有。
 */
defineProps<{
  /** 服务端回执（标签/密钥数/任务数/命中与被排除的站点）。 */
  result: SupplyKeyCreateResult
}>()

const visible = defineModel<boolean>('visible')
</script>

<style lang="scss" scoped>
.result-line {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  line-height: 1.6;
}

.result-matches,
.result-skipped {
  margin-top: 10px;
  max-height: 200px;
  overflow: auto;
  padding: 8px 10px;
  background: var(--ga-bg-subtle);
  border-radius: var(--ga-radius);
}

.result-section-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-primary);
  margin-bottom: 4px;
}

.skipped-title {
  color: var(--el-color-warning);
}

.result-match-row,
.result-skip-row {
  display: flex;
  gap: 8px;
  font-size: 12px;
  line-height: 1.7;
  align-items: baseline;
}

.result-match-name {
  color: var(--el-text-color-primary);
  flex-shrink: 0;
  font-weight: 600;
}

.result-match-meta {
  color: var(--el-text-color-secondary);
  word-break: break-all;
}
</style>
