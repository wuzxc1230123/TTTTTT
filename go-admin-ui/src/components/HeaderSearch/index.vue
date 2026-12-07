<template>
  <div :class="{'show':show}" class="header-search">
    <span class="search-btn" @click.stop="click">
      <svg-icon class-name="search-icon" icon-class="search" />
    </span>
    <el-select
      ref="headerSearchSelect"
      v-model="search"
      :remote-method="querySearch"
      filterable
      default-first-option
      remote
      placeholder="Search"
      class="header-search-select"
      @change="change"
    >
      <el-option v-for="item in options" :key="item.path" :value="item" :label="item.title.join(' > ')" />
    </el-select>
  </div>
</template>

<script>
// fuse is a lightweight fuzzy-search module
// make search results more in line with expectations
import { mapState } from 'pinia'
import { usePermissionStore } from '@/stores/permission'
import Fuse from 'fuse.js'
import path from 'path'
import { routeTitle } from '@/lang/backend'

export default {
  name: 'HeaderSearch',
  data() {
    return {
      search: '',
      options: [],
      searchPool: [],
      show: false,
      fuse: undefined
    }
  },
  computed: {
    ...mapState(usePermissionStore, { routes: 'routes' })
  },
  watch: {
    routes() {
      this.searchPool = this.generateRoutes(this.routes)
    },
    /**
     * The index stores titles, so it has to be rebuilt when they change.
     *
     * Everything else that renders a menu title translates as it renders and is
     * reactive for free. This one cannot: fuse.js indexes plain strings up
     * front, and the menu tree itself never changes on a language switch -- the
     * `routes` watcher above would not fire.
     */
    '$i18n.locale'() {
      this.searchPool = this.generateRoutes(this.routes)
    },
    searchPool(list) {
      this.initFuse(list)
    },
    show(value) {
      if (value) {
        document.body.addEventListener('click', this.close)
      } else {
        document.body.removeEventListener('click', this.close)
      }
    }
  },
  mounted() {
    this.searchPool = this.generateRoutes(this.routes)
  },
  methods: {
    click() {
      this.show = !this.show
      if (this.show) {
        this.$refs.headerSearchSelect && this.$refs.headerSearchSelect.focus()
      }
    },
    close() {
      this.$refs.headerSearchSelect && this.$refs.headerSearchSelect.blur()
      this.options = []
      this.show = false
    },
    change(val) {
      this.$router.push(val.path)
      this.search = ''
      this.options = []
      this.$nextTick(() => {
        this.show = false
      })
    },
    initFuse(list) {
      this.fuse = new Fuse(list, {
        shouldSort: true,
        threshold: 0.4,
        location: 0,
        distance: 100,
        maxPatternLength: 32,
        minMatchCharLength: 1,
        keys: [{
          name: 'title',
          weight: 0.7
        }, {
          name: 'path',
          weight: 0.3
        }]
      })
    },
    // Filter out the routes that can be displayed in the sidebar
    // And generate the internationalized title
    generateRoutes(routes, basePath = '/', prefixTitle = []) {
      let res = []

      for (const router of routes) {
        // skip hidden router
        if (router.hidden) { continue }

        const data = {
          path: path.resolve(basePath, router.path),
          title: [...prefixTitle]
        }

        // meta.title decides whether the route is worth indexing at all; the
        // string that goes IN is the translated one, or English users would be
        // searching a list of Chinese names.
        if (router.meta && router.meta.title) {
          data.title = [...data.title, routeTitle(router)]

          if (router.redirect !== 'noRedirect') {
            // only push the routes with title
            // special case: need to exclude parent router without redirect
            res.push(data)
          }
        }

        // recursive child routes
        if (router.children) {
          const tempRoutes = this.generateRoutes(router.children, data.path, data.title)
          if (tempRoutes.length >= 1) {
            res = [...res, ...tempRoutes]
          }
        }
      }
      return res
    },
    querySearch(query) {
      if (query !== '') {
        // fuse 6 returns [{ item, refIndex, score }] rather than the matched
        // objects themselves, which fuse 3 did. Assigning the wrapper straight
        // through left every option with an undefined `title`, so the template
        // threw on .join() and the dropdown rendered as "no data" -- the search
        // has not returned a usable result since that upgrade.
        this.options = this.fuse.search(query).map(result => result.item)
      } else {
        this.options = []
      }
    }
  }
}
</script>

<style lang="scss" scoped>
.header-search {
  // 右侧图标排统一走 36px 圆钮(见 Navbar 的 .right-menu-item.hover-effect)。
  // 根节点只负责把圆钮和展开后的搜索框横向排开,自身不吃满头部高度,
  // 由 .right-menu 的 flex 负责垂直居中,展开的 210px 输入框也不会撑圆钮。
  display: inline-flex;
  align-items: center;
  margin-left: 8px;
  font-size: 0 !important;

  // 圆钮配方与 Navbar 的 hover-effect 保持一致。圆套在图标这一半上而不是
  // 根节点上:search 是"图标 + 展开输入框"的复合体,输入框展开时不能把
  // 圆一起撑大。
  .search-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    width: 36px;
    height: 36px;
    font-size: 16px;
    color: var(--ga-text-2);
    border: 1px solid var(--ga-border-light);
    border-radius: 50%;
    background: var(--ga-bg-container);
    cursor: pointer;
    transition: background var(--ga-dur) var(--ga-ease),
      color var(--ga-dur) var(--ga-ease),
      border-color var(--ga-dur) var(--ga-ease);

    &:hover {
      background: var(--el-color-primary-light-9);
      border-color: var(--el-color-primary-light-5);
      color: var(--ga-brand);
    }
  }

  .header-search-select {
    font-size: 18px;
    transition: width 0.2s;
    width: 0;
    overflow: hidden;
    background: transparent;
    border-radius: 0;
    display: inline-block;
    vertical-align: middle;

    :deep(.el-input__inner) {
      border-radius: 0;
      border: 0;
      padding-left: 0;
      padding-right: 0;
      box-shadow: none !important;
      border-bottom: 1px solid #d9d9d9;
      vertical-align: middle;
    }
  }

  &.show {
    .header-search-select {
      width: 210px;
      margin-left: 10px;
    }
  }
}
</style>
