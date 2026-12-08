import { defineStore } from 'pinia'
import { login, logout, getInfo } from '@/api/user'
import { getToken, setToken, removeToken } from '@/utils/auth'
import storage from '@/utils/storage'
import { useTagsViewStore } from './tagsView'

export interface LoginPayload {
  username: string
  password: string
  code?: string
  uuid?: string
}

/** Profile payload returned by GET /api/v1/getinfo */
export interface UserInfo {
  roles: string[]
  /** 登录账号（sys_user.username）；name 是昵称（sys_user.nick_name） */
  userName?: string
  name: string
  avatar: string
  introduction: string
  permissions: string[]
}

/**
 * Session, profile and permission identifiers.
 *
 * Ported from src/store/modules/user.js. Behaviour is covered by
 * tests/unit/store/user.spec.js.
 *
 * The Vuex module also carried a `changeRoles` action, a vue-element-admin
 * demo that minted a fake `<role>-token`. Nothing referenced it, and it was the
 * only dependency this store had on the permission module, so it is dropped
 * here rather than ported.
 */
export const useUserStore = defineStore('user', {
  state: () => ({
    token: getToken() || '',
    userName: '',
    name: '',
    avatar: '',
    introduction: '',
    roles: [] as string[],
    /**
     * Permission identifiers such as 'admin:sysUser:add', read by the
     * v-permisaction directive.
     *
     * Named `permisaction`, not `permissions`: the API field is `permissions`
     * but the directive and every template read `permisaction`. Renaming either
     * side silently hides every permission-guarded control.
     */
    permisaction: [] as string[]
  }),

  actions: {
    async login(userInfo: LoginPayload) {
      const response = await login(userInfo)
      this.token = response.token
      setToken(response.token)
    },

    /**
     * Swaps in a re-signed token from the sliding-renewal flow: the backend
     * hands one back in the New-Token response header once the current token
     * passes its half-life (go-admin common/middleware/sliding_token.go), and
     * the request interceptor relays it here. Same write pair as login: state
     * for the in-memory readers, cookie for the guard and full reloads.
     */
    updateToken(token: string) {
      this.token = token
      setToken(token)
    },

    /**
     * Returns the profile itself rather than the raw envelope. The Vuex version
     * resolved with the full `{ code, data }` response while the router guard
     * destructured `{ roles }` straight off it, so `roles` was always
     * undefined. It went unnoticed because generateRoutes ignores the argument.
     */
    async getInfo(): Promise<UserInfo | undefined> {
      const response = await getInfo()

      if (!response || !response.data) {
        this.token = ''
        removeToken()
        return undefined
      }

      const { roles, name, avatar, introduction, permissions } = response.data as UserInfo

      // roles must be a non-empty array
      if (!roles || roles.length <= 0) {
        return Promise.reject(new Error('getInfo: roles must be a non-null array!'))
      }

      this.permisaction = permissions
      this.roles = roles
      // 登录账号与昵称是两个字段：修改密码弹窗亮的是账号，导航栏亮的是昵称。
      // 旧部署的 getinfo 缺 userName 时回落到昵称，别让展示位空着。
      this.userName = (response.data as UserInfo).userName || name
      this.name = name
      this.setAvatar(avatar)
      this.introduction = introduction

      return response.data
    },

    /** Relative paths are resolved against the API base url; absolute ones pass through. */
    setAvatar(avatar: string) {
      // A scheme check, not a substring: `javascript:...//http` passed indexOf.
      // Empty stays empty: prefixing '' produced a constant-404 "avatar" url
      // that the navbar rendered as a broken image.
      if (!avatar) {
        this.avatar = ''
        return
      }
      this.avatar = /^https?:\/\//i.test(avatar)
        ? avatar
        : process.env.VUE_APP_BASE_API + avatar
    },

    async LogOut() {
      // 服务端登出失败也必须清本地会话：await logout() 一旦抛错，
      // 下面整段清理（含 removeToken）会被跳过，cookie 会一直躺到
      // jwt.timeout 到期——真机部署实测踩过，见 go-admin/docs/field-issues.md。
      // 服务端 JWT 本身无吊销，/logout 的作用只是审计与过期 cookie。
      try {
        await logout()
      } catch {
        // 网络错误/5xx：不阻断本地清理
      }
      this.token = ''
      this.roles = []
      this.permisaction = []
      removeToken()
      storage.clear()
      // 页签与 keep-alive 缓存一起清：下个账号不该继承上个账号打开的页面
      // （页签栏会渲染它们，点了虽被路由守卫弹回，但状态本身就该随会话走）。
      useTagsViewStore().delAllViews()
      // TagsView restores its open tabs from sessionStorage; without this,
      // the next sign-in on the same tab inherits the previous account's
      // page titles.（TagsView 的 beforeunload 回写在 token 清空后自行跳过。）
      sessionStorage.removeItem('tabViews')
    },

    /**
     * Ends the session locally, without telling the server.
     *
     * Used where the session cannot be continued but there is nobody to log out
     * from -- the router guard calls it when the profile lookup fails, which is
     * exactly when a request to /logout would fail too.
     *
     * It clears the profile as well as the token. A caller reaching this has a
     * session it could not finish building, and leaving half of one behind means
     * the next guard pass reads `roles.length > 0` and lets the user through to
     * a page with no permissions loaded.
     */
    resetToken() {
      this.token = ''
      this.roles = []
      this.permisaction = []
      this.userName = ''
      this.name = ''
      removeToken()
      sessionStorage.removeItem('tabViews') // same hygiene as LogOut
    }
  }
})
