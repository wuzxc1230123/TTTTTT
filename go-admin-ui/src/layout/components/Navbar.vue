<template>
  <div class="navbar">
    <hamburger id="hamburger-container" :is-active="sidebar.opened" class="hamburger-container" @toggle-click="toggleSideBar" />

    <breadcrumb v-if="!topNav" id="breadcrumb-container" class="breadcrumb-container" />
    <top-nav v-if="topNav" id="topmenu-container" class="breadcrumb-container" />

    <div class="right-menu">
      <template v-if="device!=='mobile'">
        <header-search id="header-search" />

        <screenfull id="screenfull" class="right-menu-item hover-effect" />

        <settings-trigger
          v-if="showSettings"
          id="layout-settings"
          class="right-menu-item hover-effect"
          @click="$emit('open-settings')"
        />

      </template>

      <lang-select id="lang-select" class="right-menu-item hover-effect" />

      <el-dropdown class="avatar-container" trigger="hover">
        <div class="avatar-wrapper">
          <user-avatar :size="32" class="user-avatar" />
          <!-- 只亮登录账号（昵称/角色不再展示）；窄屏收起只留头像；title 兜底极端超长账号 -->
          <span v-if="device!=='mobile'" class="user-account" :title="account">{{ account }}</span>
          <i class="ri-arrow-down-s-fill" />
        </div>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item>
              <span style="display:block;" @click="openResetPwd">{{ $t('layout.resetPwd') }}</span>
            </el-dropdown-item>
            <el-dropdown-item divided>
              <span style="display:block;" @click="logout">{{ $t('layout.logout') }}</span>
            </el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>

      <!-- 与其余共享弹窗同款：defineModel('visible') 的具名 v-model -->
      <reset-pwd-dialog v-model:visible="resetPwdVisible" />
    </div>
  </div>
</template>

<script>
import { mapState } from 'pinia'
import { ElMessageBox } from 'element-plus'
import { useSettingsStore } from '@/stores/settings'
import { useAppStore } from '@/stores/app'
import { useUserStore } from '@/stores/user'
import Breadcrumb from '@/components/Breadcrumb'
import TopNav from '@/components/TopNav'
import Hamburger from '@/components/Hamburger'
import Screenfull from '@/components/Screenfull'
import HeaderSearch from '@/components/HeaderSearch'
import SettingsTrigger from '@/components/SettingsTrigger'
import LangSelect from '@/components/LangSelect'
import UserAvatar from '@/components/UserAvatar.vue'
import ResetPwdDialog from '@/components/ResetPwdDialog.vue'

export default {
  components: {
    Breadcrumb,
    TopNav,
    Hamburger,
    Screenfull,
    HeaderSearch,
    SettingsTrigger,
    LangSelect,
    UserAvatar,
    ResetPwdDialog
  },
  // The layout owns the drawer's open state; the navbar only asks for it
  emits: ['open-settings'],
  data() {
    return {
      resetPwdVisible: false
    }
  },
  computed: {
    ...mapState(useAppStore, ['sidebar', 'device']),
    ...mapState(useSettingsStore, ['topNav', 'showSettings']),
    ...mapState(useUserStore, ['userName', 'name']),
    // 头像旁亮的是登录账号；旧部署 getinfo 缺 userName 时 store 已回落到昵称
    account() {
      return this.userName || this.name || ''
    },
    setting: {
      get() {
        return useSettingsStore().showSettings
      },
      set(val) {
        useSettingsStore().changeSetting({ key: 'showSettings', value: val })
      }
    }
  },
  methods: {
    toggleSideBar() {
      useAppStore().toggleSideBar()
    },
    openResetPwd() {
      this.resetPwdVisible = true
    },
    async logout() {
      // $confirm 曾由 app.use(ElementPlus) 挂到全局;按需引入后不再全量注册,
      // 与 request.ts 同款:直接 import,显式优于隐式。
      ElMessageBox.confirm(this.$t('layout.logoutConfirm'), this.$t('common.notice'), {
        confirmButtonText: this.$t('common.confirm'),
        cancelButtonText: this.$t('common.cancel'),
        type: 'warning'
      }).then(() => {
        useUserStore().LogOut().then(() => {
          // 先回登录页，再整页刷新。原地刷新时路由守卫会把正要离开的页面写成
          // ?redirect=，下次登录就回到登出前的页面而不是首页；不带 redirect
          // 进登录页，登录后的默认落点才是首页。刷新照旧负责清掉上个账号留在
          // 内存里的动态路由、页签与 keep-alive 缓存。
          const reload = () => location.reload()
          this.$router.replace('/login').then(reload, reload)
        })
      })
    }
  }
}
</script>

<style lang="scss" scoped>
.navbar {
  height: var(--ga-header-h);
  overflow: hidden;
  position: relative;
  background: var(--ga-bg-container);
  border-bottom: 1px solid var(--ga-border-light);
  box-shadow: var(--ga-shadow-sm);

  // No accent line under the navbar. It was 2px of the most saturated colour in
  // the interface, drawn across the main column only -- so once the logo block
  // and this one were the same height, the seam under the header read as one
  // grey line on the left and a blue bar on the right. A page header divides;
  // the 1px border does that, and the brand colour is better spent on things
  // that can be clicked. It also sat 2px above the tab strip's own top border,
  // which is close enough that a missing border there read as this covering it.

  .hamburger-container {
    line-height: var(--ga-header-h);
    height: 100%;
    float: left;
    cursor: pointer;
    transition: background var(--ga-dur) var(--ga-ease);
    -webkit-tap-highlight-color: transparent;
    color: var(--ga-brand);

    &:hover {
      background: var(--ga-bg-hover)
    }
  }

  .breadcrumb-container {
    float: left;
  }

  .errLog-container {
    display: inline-block;
    vertical-align: top;
  }

  .right-menu {
    float: right;
    height: 100%;
    // 这行子项靠 flex 垂直居中。曾经由 line-height: var(--ga-header-h) 承担
    // 居中,但圆形按钮改成 36px 定高的 inline-flex 后仍在基线行盒里定位,
    // 56px 头部中圆块实测落到 top 29.8px、下缘溢出 9.8px——基线对齐只会
    // 把定高盒子按"基线 + x 高一半"下坠,救不回来,必须换 flex。
    display: flex;
    align-items: center;

    &:focus {
      outline: none;
    }

    .right-menu-item {
      display: inline-block;
      padding: 0 10px;
      height: 100%;
      font-size: 18px;
      color: var(--ga-text-2);

      // Icon actions read as round instrument buttons: a 36px circle with a
      // quiet border, lighting up in the accent family on hover. Every entry
      // in this row (search is its own popover trigger aside) is icon-only,
      // so the circle costs nothing in width.
      &.hover-effect {
        cursor: pointer;
        display: inline-flex;
        align-items: center;
        justify-content: center;
        width: 36px;
        height: 36px;
        margin-left: 8px;
        padding: 0;
        font-size: 16px;
        border: 1px solid var(--ga-border-light);
        border-radius: 50%;
        background: var(--ga-bg-container);
        transition: background var(--ga-dur) var(--ga-ease),
          color var(--ga-dur) var(--ga-ease),
          border-color var(--ga-dur) var(--ga-ease);

        &:hover {
          background: var(--el-color-primary-light-9);
          border-color: var(--el-color-primary-light-5);
          color: var(--ga-brand);
        }
      }
    }

    .avatar-container {
      // 头像区是"头像 + 箭头"的胶囊,不是 36px 圆钮:圆钮的定宽边框只圈得
      // 住头像,箭头会溢出圆外,悬停变色也会按圆而不是按胶囊发生(此前挂
      // hover-effect 就是这个效果)。这里只负责在行内居中并留出右边距,
      // 悬停反馈交给下方 avatar-wrapper 的胶囊底色。
      display: inline-flex;
      align-items: center;
      height: 100%;
      margin-left: 8px;
      margin-right: 20px;

      // The user area is one quiet capsule: avatar + caret inside a single
      // pill that fills on hover, instead of a ringed avatar with a floating
      // caret bolted on beside it. (margin-top 曾是给基线错位打的补丁,flex
      // 居中后会把胶囊推出 36px 圆的下缘,已移除。)
      .avatar-wrapper {
        position: relative;
        display: flex;
        align-items: center;
        gap: 6px;
        padding: 4px 10px 4px 4px;
        border-radius: var(--ga-radius-pill);
        cursor: pointer;
        transition: background var(--ga-dur) var(--ga-ease);

        &:hover {
          background: var(--ga-bg-hover);
        }

        .user-avatar {
          cursor: pointer;
        }

        // 头像右侧只亮登录账号：窄屏由模板上的 device 判断收起。宽度上限不再卡
        // 160px——账号创建口径本就是 32 字符（maxlength=32），32em 按最宽的全角
        // 字符算也装得下，正常账号永远完整直显。flex 子项一旦带 overflow:hidden
        // 自动最小宽度就归零，空间一紧会被挤到只剩开头几个字，flex-shrink:0 把
        // 这条路堵死。省略号只留给 32em 也装不下的怪物账号，悬停 title 亮全名。
        .user-account {
          flex-shrink: 0;
          max-width: 32em;
          font-size: 14px;
          font-weight: 600;
          color: var(--ga-text-1);
          white-space: nowrap;
          overflow: hidden;
          text-overflow: ellipsis;
          // 行高必须显式给足：normalize.css 的 html line-height:1.15 传下来，
          // 14px 行盒装不下 Helvetica 的 g/y 下降部，overflow:hidden（为横向
          // 省略号而挂）会连带把字尾底部裁掉。1.5 让墨迹收回盒内，胶囊里的
          // 垂直居中由 flex 承担，行高变大不影响布局。
          line-height: 1.5;
        }

        .ri-arrow-down-s-fill {
          cursor: pointer;
          font-size: 12px;
          color: var(--ga-text-3);
        }
      }
    }
  }
}
</style>
