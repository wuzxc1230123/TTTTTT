<template>
  <!-- 提交成功弹窗：不整页跳结果卡，表单保留、密钥已就地清空；只给主表信息
       （批次名称 + 命中/失败数量），不展示子表渠道明细（渠道名称/推送状态不
       下发给用户）；明细与运维入口在管理端「渠道管理」页。推送在请求内同步
       完成，没有「后台推送中」；replayed 是重复提交的回放（原批次原样带回），
       单独说明。 -->
  <el-dialog
    v-model="visible"
    :title="replayed ? $t('nasub.upload.replayTitle') : $t('nasub.upload.resultTitle', { count: okCount })"
    width="460px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <template v-if="replayed">
      <div class="result-batch">
        {{ $t('nasub.upload.replayBody', { label, count: replayedCount }) }}
      </div>
      <div class="result-batch">{{ $t('nasub.upload.replayHint') }}</div>
    </template>
    <template v-else>
      <div class="result-batch">
        <template v-if="(lines ?? 0) > 1">
          <!-- 逐行口径：一次提交拆成多行、每行各成一个批次（主表行），与单发
               的「批次 {label}」口径分开说 -->
          {{ $t('nasub.upload.resultLoopBatch', { label, lines }) }}
        </template>
        <template v-else>{{ $t('nasub.upload.resultBatch', { label }) }}</template>
        <template v-if="failedCount > 0">
          · {{ $t('nasub.upload.resultFailed', { failed: failedCount }) }}
        </template>
      </div>
      <!-- 失败命中逐条列出：模板名 + 拒绝原因（站点停收/失联/定型失败） -->
      <div v-if="failedCount > 0" class="result-failed">
        <div class="result-failed-title">{{ $t('nasub.upload.resultFailedList', { failed: failedCount }) }}</div>
        <div v-for="m in failedMatches" :key="`${m.template_id}-${m.pool_id}`" class="result-failed-row">
          <span class="result-failed-name">{{ m.template_name || `#${m.template_id}` }}</span>
          <span class="result-failed-msg">{{ m.msg }}</span>
        </div>
      </div>
      <div class="result-batch">{{ $t('nasub.upload.resultMainOnly') }}</div>
      <!-- 逐行提交有失败留框的行时，不说「密钥已清空」：留了几行、怎么办 -->
      <div v-if="(keptLines ?? 0) > 0" class="result-batch">
        {{ $t('nasub.upload.resultLinesKept', { n: keptLines }) }}
      </div>
      <div v-else class="result-batch">{{ $t('nasub.upload.resultKeyCleared') }}</div>
    </template>

    <template #footer>
      <el-button type="primary" @click="visible = false">{{ $t('common.dialogConfirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'

import type { ChannelMatchOutcome } from '@/api/nasub'

/**
 * 上号回执弹窗（上号面板与两侧入口共用）：只读展示，状态由调用方持有——
 * 回放（replayed）如实说明「返回的是已有批次」，不报成「提交了 0 个渠道」；
 * 逐行提交（lines>1）说明「每行各成一个批次」，失败留框的行（keptLines>0）
 * 不说「密钥已清空」。
 */
const props = defineProps<{
  /** 批次名称（主表）；逐行口径下是提交时的标识。 */
  label: string
  /** 命中结果：每条一个模板的推送结果。 */
  matches: ChannelMatchOutcome[]
  /** 服务端判定本次是重复提交（同 request_id 的重试），没有新建渠道。 */
  replayed: boolean
  /** 回放带回的原批次渠道数。 */
  replayedCount: number
  /** 逐行提交的行数（>1 时按逐行口径说话）；单发路径缺省 0。 */
  lines?: number
  /** 失败/未试而留在输入框的行数（>0 时不说「密钥已清空」）。 */
  keptLines?: number
}>()

const visible = defineModel<boolean>('visible')

const okCount = computed(() => props.matches.filter(m => m.ok).length)
const failedCount = computed(() => props.matches.length - okCount.value)
// 失败命中逐条列出：模板名 + 原因（站点停收/失联等拒绝文案在此可见）——
// 只显示数量会让「该模板的站点已停止接收新渠道」这类原因被吞掉。
const failedMatches = computed(() => props.matches.filter(m => !m.ok))
</script>

<style lang="scss" scoped>
// 结果弹窗内容行
.result-batch {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  line-height: 1.6;
}

// 失败命中列表：逐条模板 + 原因，超出弹窗高度就内滚
.result-failed {
  margin-top: 10px;
  max-height: 180px;
  overflow: auto;
  padding: 8px 10px;
  background: var(--ga-bg-subtle);
  border-radius: var(--ga-radius);

  .result-failed-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--el-color-danger);
    margin-bottom: 4px;
  }

  .result-failed-row {
    display: flex;
    gap: 8px;
    font-size: 12px;
    line-height: 1.7;
    align-items: baseline;
  }

  .result-failed-name {
    color: var(--el-text-color-primary);
    flex-shrink: 0;
  }

  .result-failed-msg {
    color: var(--el-text-color-secondary);
    word-break: break-all;
  }
}
</style>
