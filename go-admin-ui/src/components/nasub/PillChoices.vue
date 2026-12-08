<template>
  <div class="pill-choices" :class="[`is-${variant}`, { 'is-error': error }]">
    <button
      v-for="o in options"
      :key="o.key"
      type="button"
      class="pill"
      :class="{ 'is-active': o.key === modelValue }"
      @click="emit('update:modelValue', o.key)"
    >{{ o.label }}</button>
  </div>
</template>

<script setup lang="ts">
/**
 * 单选胶囊：一行圆角按钮，选中的一枚实心主色（参考 tokenrio 上传页）。上号页
 * 的两处用它——渠道分组的方案胶囊（chip：大一号，选中带阴影与加粗）与 AWS
 * 密钥形态的切换（mode：小一号）。error 把未选中的胶囊描成警示色：提交前
 * 「必选」的就地提示。选项文案由调用方给（已过 i18n）。
 */
withDefaults(defineProps<{
  /** 选中的那一枚：options 里某一项的 key。 */
  modelValue: string | number
  options: { key: string | number; label: string }[]
  /** 外观：chip（渠道分组方案胶囊）或 mode（密钥形态）。 */
  variant?: 'chip' | 'mode'
  /** 必选而未选：未选中的胶囊描警示色。 */
  error?: boolean
}>(), { variant: 'chip', error: false })

const emit = defineEmits<{
  'update:modelValue': [key: string | number]
}>()
</script>

<style lang="scss" scoped>
.pill-choices {
  display: flex;
  flex-wrap: wrap;
}

.pill {
  border: 1px solid var(--el-border-color);
  border-radius: 999px;
  background: var(--el-bg-color);
  color: var(--el-text-color-regular);
  font-size: 13px;
  cursor: pointer;

  &:hover {
    border-color: var(--el-color-primary-light-5);
  }

  &.is-active {
    border-color: var(--el-color-primary);
    background: var(--el-color-primary);
  }
}

// 方案胶囊（渠道分组）：选中 = 主色填充反白 + 阴影，上下留足呼吸感
.pill-choices.is-chip {
  gap: 10px;

  .pill {
    padding: 7px 18px;
    line-height: 1.4;
    transition: border-color 0.2s, background 0.2s, color 0.2s, box-shadow 0.2s;

    &:hover {
      color: var(--el-color-primary);
    }

    &.is-active {
      color: var(--ga-text-inverse);
      font-weight: 600;
      box-shadow: var(--ga-shadow);
    }
  }
}

// 密钥形态胶囊（Bedrock 密钥 / Claude 代理 api.aws）：选中实心主色白字
.pill-choices.is-mode {
  gap: 8px;

  .pill {
    padding: 6px 16px;
    transition: border-color 0.2s, background 0.2s, color 0.2s;

    &.is-active {
      color: #fff;
    }
  }
}

.pill-choices.is-error .pill:not(.is-active) {
  border-color: var(--el-color-danger-light-5);
}
</style>
