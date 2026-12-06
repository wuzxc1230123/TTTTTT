<template>
  <div :class="{'has-logo':showLogo}">
    <logo v-if="showLogo" :collapse="isCollapse" />
    <el-scrollbar wrap-class="scrollbar-wrapper">
      <!-- No background-color or text-color props: Element Plus turns those
           into inline styles that the stylesheet then has to out-!important,
           which is how the light rail came to render white text on white.
           Colours come from the --rail-* variables instead, resolved by the
           rail class the layout puts on the container. -->
      <!-- 所有目录默认展开：default-openeds 列全每个子菜单的 index。不开
           unique-opened——手风琴会在点开任意一个目录时收起其余的，与"默认
           全展开"打架。 -->
      <el-menu
        ref="menu"
        :default-active="activeMenu"
        :default-openeds="defaultOpeneds"
        :collapse="isCollapse"
        :active-text-color="theme"
        :collapse-transition="true"
        :router="true"
        mode="vertical"
      >
        <sidebar-item
          v-for="(route) in sidebarRouters"
          :key="route.path"
          :item="route"
          :base-path="route.path"
        />

      </el-menu>
    </el-scrollbar>
  </div>
</template>

<script>
import { mapState } from 'pinia'
import { useSettingsStore } from '@/stores/settings'
import { useAppStore } from '@/stores/app'
import { usePermissionStore } from '@/stores/permission'
import Logo from './Logo'
import SidebarItem from './SidebarItem'
import { submenuIndexes } from './submenuIndexes'
import variables from '@/styles/variables.module.scss'

export default {
  components: { SidebarItem, Logo },
  computed: {
    ...mapState(usePermissionStore, ['sidebarRouters']),
    ...mapState(useAppStore, ['sidebar']),
    activeMenu() {
      const route = this.$route
      const { meta, path } = route
      // if set path, the sidebar will highlight the path you set
      if (meta.activeMenu) {
        return meta.activeMenu
      }
      return path
    },
    ...mapState(useSettingsStore, ['theme', 'themeStyle']),
    ...mapState(useSettingsStore, { showLogo: 'sidebarLogo' }),
    variables() {
      return variables
    },
    isCollapse() {
      return !this.sidebar.opened
    },
    // 所有目录默认展开。default-openeds 只在 el-menu 创建那一刻被读一次，
    // 而守卫的 generateRoutes 先于布局渲染跑完，所以首屏拿到的就是完整清单。
    defaultOpeneds() {
      return submenuIndexes(this.sidebarRouters)
    }
  },
  watch: {
    // el-menu 折叠时清空展开态；展开回来只重开当前路由所在的那一条（el-menu
    // 的 initMenu）。这里把默认的"全展开"补回去。
    //
    // 时序是关键：ul 以 collapse 为 key 整棵重建，重建走 collapse-transition
    // 的 out-in——旧树 leave（300ms）结束后新树才挂载，子菜单在新树 mounted
    // 时才把 index 登记进 el-menu。折叠翻转后的 $nextTick 处在新树挂载之前，
    // 此时 open() 在它内部取不到 index 而抛错，forEach 随之中断（真机实测
    // 只补开 default-active 链上的一条，其余保持收起；jsdom 里 transition
    // 立即完成，复现不了）。所以等动画结束后再补开，并逐条容错；openMenu
    // 对已展开的 index 幂等，重复调用无害。
    isCollapse(collapsed) {
      if (collapsed) return
      setTimeout(() => {
        this.defaultOpeneds.forEach(index => {
          try {
            this.$refs.menu.open(index)
          } catch {
            // 该子菜单尚未登记进 el-menu：跳过，不影响其余目录
          }
        })
      }, 400)
    }
  },
  mounted() {

  },
  methods: {

  }
}
</script>
