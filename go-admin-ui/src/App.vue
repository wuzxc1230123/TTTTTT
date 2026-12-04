<template>
  <!-- Element Plus reads its own locale from an injected config, so its date
       picker, pagination and empty states only follow a language change when
       the app is wrapped like this. Passing `locale` to app.use(ElementPlus)
       fixes it at boot instead. -->
  <el-config-provider :locale="elementLocale">
    <!-- 根容器不再用 id="app":挂载点(index.html)已占用该 id,这里重复
         会让 DOM 出现两个 #app,任何按 id 的查询(getElementById/
         querySelector('#app'))都只命中外层挂载点。 -->
    <div class="app-root">
      <router-view />
    </div>
  </el-config-provider>
</template>

<script>
import { watch } from 'vue'
import { elementLocale } from '@/lang'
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

    return { elementLocale }
  },
  mounted() {
    // 声明: 百度统计统计相关下载使用量无别的用途
    // 可自行删除
    var _hmt = _hmt || []
    ;(function() {
      var hm = document.createElement('script')
      hm.src = 'https://hm.baidu.com/hm.js?1d2d61263f13e4b288c8da19ad3ff56d'
      var s = document.getElementsByTagName('script')[0]
      s.parentNode.insertBefore(hm, s)
    })()
  }
}
</script>

