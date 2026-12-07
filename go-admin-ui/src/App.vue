<template>
  <!-- Element Plus reads its own locale from an injected config, so its date
       picker, pagination and empty states only follow a language change when
       the app is wrapped like this. Passing `locale` to app.use(ElementPlus)
       fixes it at boot instead. -->
  <el-config-provider :locale="elementLocale" :size="epSize">
    <!-- 根容器不再用 id="app":挂载点(index.html)已占用该 id,这里重复
         会让 DOM 出现两个 #app,任何按 id 的查询(getElementById/
         querySelector('#app'))都只命中外层挂载点。 -->
    <div class="app-root">
      <router-view />
    </div>
  </el-config-provider>
</template>

<script>
import { computed, watch } from 'vue'
import { elementLocale } from '@/lang'
import { useAppStore } from '@/stores/app'
import { useUserStore } from '@/stores/user'
import { applyWatermark, removeWatermark } from '@/utils/watermark'

export default {
  name: 'App',
  setup() {
    // 账号水印:登录且取到姓名后整站平铺用户名,退出即清。
    // 与 permission.js 的取值路径一致(name 只能来自 getInfo),因此这里
    // 不需要感知路由——公开页未登录时两个值必然为空。
    const userStore = useUserStore()
    watch(
      () => [userStore.token, userStore.name],
      ([token, name]) => {
        if (token && name) applyWatermark(name)
        else removeWatermark()
      },
      { immediate: true }
    )

    // 组件尺寸经 config-provider 下发,接替全量引入时代
    // app.use(ElementPlus, { size }) 的职责。存量 cookie 里可能存着
    // ElementUI 时代的 'medium'(store 的缺省),EP v2 只认 large/default/
    // small,越界的归一回 'default'——与旧插件拿到非法值后的实际渲染一致。
    const appStore = useAppStore()
    const epSize = computed(() =>
      ['large', 'default', 'small'].includes(appStore.size) ? appStore.size : 'default'
    )

    return { elementLocale, epSize }
  }
}
</script>

