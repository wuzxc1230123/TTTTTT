<template>
  <div class="tags-view-container">
    <el-tabs
      v-model="activeTab"
      type="card"
      class="tags-view-tabs"
      @tab-click="handleTabClick"
      @tab-remove="handleTabRemove"
    >
      <el-tab-pane
        v-for="item in visitedViews"
        :key="item.path"
        :label="item.title"
        :name="item.path"
        :closable="!isAffix(item)"
      />
    </el-tabs>
  </div>
</template>

<script>
import { mapState } from 'pinia'
import path from 'path'
import { useTagsViewStore } from '@/stores/tagsView'
import { usePermissionStore } from '@/stores/permission'

export default {
  name: 'TagsView',
  data() {
    return {
      affixTags: []
    }
  },
  computed: {
    activeTab: {
      get() {
        return this.$route.path
      },
      set() {}
    },
    ...mapState(useTagsViewStore, ['visitedViews']),
    ...mapState(usePermissionStore, ['routes'])
  },
  watch: {
    $route() {
      this.addTags()
    }
  },
  mounted() {
    this.initTags()
    this.addTags()
  },
  methods: {
    isAffix(tag) {
      return tag.meta && tag.meta.affix
    },
    filterAffixTags(routes, basePath = '/') {
      let tags = []
      routes.forEach(route => {
        if (route.meta && route.meta.affix) {
          const tagPath = path.resolve(basePath, route.path)
          tags.push({
            fullPath: tagPath,
            path: tagPath,
            name: route.name,
            meta: { ...route.meta }
          })
        }
        if (route.children) {
          const tempTags = this.filterAffixTags(route.children, route.path)
          if (tempTags.length >= 1) {
            tags = [...tags, ...tempTags]
          }
        }
      })
      return tags
    },
    initTags() {
      const affixTags = (this.affixTags = this.filterAffixTags(this.routes))
      for (const tag of affixTags) {
        if (tag.name) {
          useTagsViewStore().addVisitedView(tag)
        }
      }
    },
    addTags() {
      const { name } = this.$route
      if (name) {
        useTagsViewStore().addView(this.$route)
      }
    },
    handleTabClick(tab) {
      const targetPath = tab.props.name
      if (targetPath !== this.$route.path) {
        this.$router.push(targetPath)
      }
    },
    handleTabRemove(targetPath) {
      const view = this.visitedViews.find(v => v.path === targetPath)
      if (!view) return

      const { visitedViews } = useTagsViewStore().delView(view)
      if (targetPath === this.$route.path) {
        const lastView = visitedViews[visitedViews.length - 1]
        if (lastView) {
          this.$router.push(lastView.fullPath || lastView.path)
        } else {
          this.$router.push('/')
        }
      }
    }
  }
}
</script>

<style lang="scss" scoped>
.tags-view-container {
  height: 36px;
  width: 100%;
  background: var(--ga-bg-container);
  border-bottom: 1px solid var(--ga-border-light);
  box-shadow: none;

  .tags-view-tabs {
    height: 36px;

    :deep(.el-tabs__header) {
      margin: 0;
      border-bottom: none;
    }

    :deep(.el-tabs__nav-wrap) {
      margin-bottom: 0;

      // 页签是页面上唯一保留 tab 形态的地方,选中页签的底部指示线与胶囊
      // 形态互相打架,收掉。
      &::after {
        display: none;
      }
    }

    :deep(.el-tabs__nav) {
      border: none;
    }

    // 页签重设计为胶囊:选中 = 白底浮起 + 主色字,未选 = 透明灰字。
    // 原先的描边梯形 tab 与现主题的胶囊语言冲突。
    :deep(.el-tabs__item) {
      height: 26px;
      line-height: 26px;
      margin: 5px 6px 0 0;
      padding: 0 12px;
      font-size: 12px;
      color: var(--ga-text-2);
      border: none;
      border-radius: var(--ga-radius-pill);
      transition: background var(--ga-dur) var(--ga-ease),
        color var(--ga-dur) var(--ga-ease);

      &:first-child {
        margin-left: 8px;
      }

      &.is-active {
        color: var(--ga-brand);
        font-weight: 500;
        background-color: var(--ga-bg-container);
        box-shadow: var(--ga-shadow-sm), 0 0 0 1px var(--ga-border-light);
      }

      &:not(.is-active):hover {
        color: var(--ga-brand);
        background-color: var(--ga-bg-hover);
      }
    }

    :deep(.el-tabs__item .is-icon-close) {
      margin-left: 4px;
    }
  }
}
</style>
