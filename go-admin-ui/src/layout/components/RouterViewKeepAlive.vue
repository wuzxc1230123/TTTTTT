<template>
  <!--
    带缓存的 router-view。

    keep-alive 的 include 按组件 name 匹配，而 cachedViews 里存的是叶子路由的
    name。若某一层只写裸 <router-view />，该层渲染出的是下一级组件，它自己不受
    keep-alive 管辖，叶子页每次进入都会重建 —— 二级菜单（Layout > 容器 > 叶子）
    的缓存正是这样失效的。

    因此凡是承载子路由的位置都应使用本组件，而非裸 router-view。

    曾经这里包着一层 <transition mode="out-in">，它被反复证明不可靠：离开
    容器、同容器换叶子、弹窗关闭后立即导航……每种时序都可能让 afterLeave
    永远不来——旧页面 DOM 滞留在屏幕上（URL、侧边栏、面包屑却已经切走），
    后续导航全部被同一个等待 hold，直到刷新。真机测试中它还派生出两类
    更隐蔽的症状：滞留 DOM 变成"僵尸实例"（点击无响应、保存成功后弹窗
    "不关闭"——响应其实发生在新实例上），以及 keep-alive 反复重建实例
    （首页看板的轮询定时器成倍叠加）。修复尝试过两轮（showingContainer、
    容器 key）仍有新场景踩进来，这里统一改为即时切换、不播过渡动画：
    旧视图立即卸载，新视图立即挂载，一类问题连根移除。
  -->
  <router-view v-slot="{ Component, route }">
    <keep-alive :include="cachedViews">
      <component :is="Component" :key="viewKey(Component, route)" />
    </keep-alive>
  </router-view>
</template>

<script>
import { mapState } from 'pinia'
import { useTagsViewStore } from '@/stores/tagsView'

export default {
  name: 'RouterViewKeepAlive',
  props: {
    // 保留 prop 以兼容既有调用方（AppMain 传 transition="fade-transform"），
    // 但过渡已移除，见模板注释。
    transition: {
      type: String,
      default: ''
    }
  },
  computed: {
    ...mapState(useTagsViewStore, ['cachedViews'])
  },
  watch: {
    // 缓存白名单的原喂养点是 TagsView 组件的路由 watch——标签栏一关
    // （settings.js tagsView: false），cachedViews 就再也没有人喂，
    // keep-alive 整体失效，回访页面全部重新拉接口。喂养点收编到这里：
    // keep-alive 自己养自己的白名单，与标签栏开或关无关。
    // addView 幂等（visitedViews 按 path、cachedViews 按 name 去重），
    // TagsView 开着时的重复投喂无害；noCache 由 addCachedView 自己看。
    $route: {
      immediate: true,
      handler() {
        if (this.$route.name) {
          useTagsViewStore().addView(this.$route)
        }
      }
    }
  },
  methods: {
    /**
     * The key for the component THIS router-view renders.
     *
     * A two-level menu (Layout > container > leaf) stacks two of these, and
     * they render different things: the outer one renders the container, the
     * inner one the leaf. Keying both on route.path gave the container a key
     * that changed whenever its children swapped, so moving between two leaves
     * of the same container tore the container down and rebuilt it. So a
     * container is keyed on its own record's path, which does not change while
     * its children swap. The leaf keeps the resolved path: two ids of one
     * parameterised route are two pages and must not share a cached instance.
     */
    viewKey(Component, route) {
      const type = Component && Component.type
      const matched = route.matched
      const index = matched.findIndex(record => record.components && record.components.default === type)
      const isContainer = index !== -1 && index !== matched.length - 1
      return isContainer ? matched[index].path : route.path
    }
  }
}
</script>
