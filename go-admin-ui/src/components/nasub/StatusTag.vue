<template>
  <el-tag :type="tag" size="small" disable-transitions>{{ $t(labelKey) }}</el-tag>
</template>

<script setup lang="ts">
/**
 * 语义状态标签的薄渲染：标签色与文案键由 channelStatus.ts 的映射表给出，
 * 本组件只负责 el-tag 的统一形态（small + 关闭动画），各页不再自配色。
 */
defineProps<{
  labelKey: string
  tag: 'success' | 'info' | 'warning' | 'danger' | 'primary'
}>()
</script>
