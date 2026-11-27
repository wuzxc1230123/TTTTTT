<template>
  <el-avatar
    class="user-avatar"
    :size="size"
    :src="display || undefined"
  >{{ initial }}</el-avatar>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useUserStore } from '@/stores/user'

/**
 * The signed-in user's avatar, the one entry point used across the app:
 * the image when there is one (falling back to the name initial if the url
 * is broken), the initial otherwise — never a raw <img> pointing at an
 * empty address, which is what used to render as a broken icon on every
 * page (see stores/user.ts setAvatar and Navbar before this component).
 */
const props = withDefaults(defineProps<{
  /** Diameter in px; the initial scales with it */
  size?: number
  /** Overrides the store avatar (the profile cropper previews locally) */
  src?: string
}>(), {
  size: 40,
  src: ''
})

const userStore = useUserStore()

const display = computed(() => props.src || userStore.avatar)
const initial = computed(() => {
  const first = (userStore.name || '').trim().charAt(0).toUpperCase()
  return first || 'U'
})
</script>

<style scoped>
.user-avatar {
  background: linear-gradient(135deg, #1c4e80, #2a6db5);
  color: #fff;
  font-weight: 600;
  flex-shrink: 0;
  /* The initial scales with the diameter: 56px -> ~20px, 32px -> ~12px. */
  font-size: calc(v-bind(size) * 0.36px);
}
</style>
