<template>
  <div class="login-page">
    <!-- 左：深色科技叙事面板——slate 底、发光网格、粒子网、HUD 角标与状态行 -->
    <section class="brand-pane">
      <particle-field variant="dark" />

      <!-- HUD 四角括号：锚定面板边缘的仪表台语气，纯装饰 -->
      <div class="brand-frame" aria-hidden="true">
        <i class="corner corner-tl" />
        <i class="corner corner-tr" />
        <i class="corner corner-bl" />
        <i class="corner corner-br" />
      </div>

      <div class="brand-inner">
        <div class="brand-logo">AI</div>
        <div class="brand-copy">
          <h1 class="brand-title">{{ appName }}</h1>
          <p class="brand-subtitle">{{ $t('login.subtitle') }}</p>
        </div>
        <!-- 装饰性状态行：等宽字体的遥测语气，aria-hidden 不进可读树 -->
        <div class="brand-status" aria-hidden="true">
          <span class="status-dot" />
          <span class="status-text">SYSTEM ONLINE</span>
        </div>
      </div>
    </section>

    <!-- 右：浅色表单区——锚定令牌铺底 + 蓝图网格，白玻璃卡承载表单 -->
    <section class="form-pane">
      <lang-select id="lang-select" class="lang-switch" />

      <!-- 表单面板（.login-card 类名是 e2e 契约，改名先改测试） -->
      <section class="login-card">
        <el-form
          ref="loginForm"
          :model="loginForm"
          :rules="loginRules"
          class="login-form"
          @submit.prevent
        >
          <el-form-item prop="username">
            <el-input
              ref="username"
              v-model="loginForm.username"
              :placeholder="$t('login.usernamePlaceholder')"
              :prefix-icon="User"
              name="username"
              type="text"
              tabindex="1"
              autocomplete="username"
              size="large"
            />
          </el-form-item>

          <el-form-item prop="password">
            <el-input
              ref="password"
              v-model="loginForm.password"
              :type="passwordType"
              :placeholder="$t('login.passwordPlaceholder')"
              :prefix-icon="Lock"
              name="password"
              tabindex="2"
              autocomplete="current-password"
              size="large"
              @keyup.enter="handleLogin"
            >
              <template #suffix>
                <el-icon class="pwd-toggle" @click="showPwd">
                  <component :is="passwordType === 'password' ? View : Hide" />
                </el-icon>
              </template>
            </el-input>
          </el-form-item>

          <el-form-item prop="code">
            <div class="captcha-row">
              <el-input
                v-model="loginForm.code"
                :placeholder="$t('login.captchaPlaceholder')"
                :prefix-icon="Key"
                name="code"
                tabindex="3"
                size="large"
                @keyup.enter="handleLogin"
              />
              <button
                type="button"
                class="captcha-wrap"
                :title="$t('login.captchaRefresh')"
                @click="getCode"
              >
                <img v-if="codeUrl" :src="codeUrl" class="captcha-img" :alt="$t('login.captcha')">
              </button>
            </div>
          </el-form-item>

          <el-button
            :loading="loading"
            type="primary"
            size="large"
            class="login-btn"
            @click.prevent="handleLogin"
          >
            <span v-if="!loading">{{ $t('login.submit') }}</span>
            <span v-else>{{ $t('login.submitting') }}</span>
          </el-button>

          <p class="login-tip">{{ $t('login.forgotPassword') }}</p>
        </el-form>
      </section>
    </section>
  </div>
</template>

<script>
import { getCodeImg } from '@/api/login'
import { useSystemStore } from '@/stores/system'
import { useUserStore } from '@/stores/user'
import { translateAppName } from '@/lang/backend'
import { User, Lock, Key, View, Hide } from '@element-plus/icons-vue'
import LangSelect from '@/components/LangSelect'
import ParticleField from './ParticleField.vue'

export default {
  name: 'LoginPage',
  components: { LangSelect, ParticleField },
  setup() {
    return { User, Lock, Key, View, Hide }
  },
  data() {
    return {
      codeUrl: '',
      loginForm: {
        username: '',
        password: '',
        code: '',
        uuid: ''
      },
      passwordType: 'password',
      loading: false,
      redirect: undefined,
      otherQuery: {},
      sysInfo: ''
    }
  },
  computed: {
    // Same rule as the sidebar logo: configured name mapped into the current
    // language, common.appName when nothing is configured.
    appName() {
      return translateAppName(this.sysInfo && this.sysInfo.sys_app_name) || this.$t('common.appName')
    },
    loginRules() {
      return {
        username: [{ required: true, trigger: 'blur', message: this.$t('login.rules.username') }],
        password: [{ required: true, trigger: 'blur', message: this.$t('login.rules.password') }],
        code: [{ required: true, trigger: 'change', message: this.$t('login.rules.captcha') }]
      }
    }
  },
  watch: {
    $route: {
      handler(route) {
        const query = route.query
        if (query) {
          this.redirect = query.redirect
          this.otherQuery = this.getOtherQuery(query)
        }
      },
      immediate: true
    }
  },
  created() {
    this.getCode()
    this.getSystemSetting()
  },
  mounted() {
    if (!this.loginForm.username) {
      this.$refs.username.focus()
    } else if (this.loginForm.password) {
      this.$refs.password.focus()
    }
  },
  methods: {
    getSystemSetting() {
      useSystemStore().settingDetail().then((ret) => {
        this.sysInfo = ret
        // 走 translateAppName:英文界面下浏览器页签也显示映射后的名字
        document.title = translateAppName(ret.sys_app_name)
      })
    },
    getCode() {
      this.codeUrl = ''
      getCodeImg().then((res) => {
        if (res !== undefined) {
          this.codeUrl = res.data
          this.loginForm.uuid = res.id
        }
      })
    },
    showPwd() {
      if (this.passwordType === 'password') {
        this.passwordType = ''
      } else {
        this.passwordType = 'password'
      }
      this.$nextTick(() => this.$refs.password.focus())
    },
    handleLogin() {
      this.$refs.loginForm.validate((valid) => {
        if (valid) {
          this.loading = true
          useUserStore()
            .login(this.loginForm)
            .then(() => {
              // 登录默认进平台数据看板；带 redirect 参数（会话过期回跳）才去原页
              this.$router.push({ path: this.redirect || '/dashboard', query: this.otherQuery }).catch(() => {})
            })
            .catch(() => {
              this.loading = false
              this.getCode()
            })
        }
      })
    },
    getOtherQuery(query) {
      return Object.keys(query).reduce((acc, cur) => {
        if (cur !== 'redirect') acc[cur] = query[cur]
        return acc
      }, {})
    }
  }
}
</script>

<style lang="scss" scoped>
// 双色分屏：左侧深色 slate 科技叙事面板（网格 + 粒子网 + HUD 装饰），
// 右侧浅色锚定面铺底、白玻璃卡承载表单。深色面板的底色是登录页局部
// 值（中性 slate，刻意避开 --ga-navy 海军蓝）；浅色一侧读 --ga-anchor
// 锚定令牌。装饰全部在背景层与独立组件里，表单结构零耦合；
// reduced-motion 下粒子静止、动画全停。
.login-page {
  min-height: 100%;
  display: flex;
  overflow: hidden;
}

.lang-switch {
  position: absolute;
  top: 16px;
  right: 24px;
  z-index: 10;
}

// ── 左面板：深色科技叙事 ────────────────────────────────────────────
// slate 渐变打底，网格与双色辉光作装饰层，粒子网在内容之下流动。
.brand-pane {
  position: relative;
  flex: 0 0 50%;
  min-width: 420px;
  display: flex;
  align-items: center;
  overflow: hidden;
  background: linear-gradient(168deg, #101b2c 0%, #0a1220 100%);

  // 发光网格：白线 24px 方格，径向蒙版让内容区可见、边缘淡出——
  // 边缘交给 HUD 角括号锚定
  &::before {
    content: '';
    position: absolute;
    inset: 0;
    background-image:
      linear-gradient(rgba(255, 255, 255, 0.05) 1px, transparent 1px),
      linear-gradient(90deg, rgba(255, 255, 255, 0.05) 1px, transparent 1px);
    background-size: 24px 24px;
    -webkit-mask-image: radial-gradient(ellipse 90% 80% at 30% 45%, #000 0%, transparent 78%);
    mask-image: radial-gradient(ellipse 90% 80% at 30% 45%, #000 0%, transparent 78%);
    pointer-events: none;
  }

  // 双色辉光：青光在品牌区上方、蓝光沉在右下角，深底上替代光斑
  &::after {
    content: '';
    position: absolute;
    inset: 0;
    background:
      radial-gradient(ellipse 55% 45% at 22% 16%, rgba(0, 169, 179, 0.20) 0%, transparent 70%),
      radial-gradient(ellipse 50% 42% at 84% 82%, rgba(62, 164, 236, 0.16) 0%, transparent 70%);
    pointer-events: none;
  }
}

// HUD 四角括号：青色发丝线，描出仪表台的取景框
.brand-frame {
  position: absolute;
  inset: 18px;
  pointer-events: none;

  .corner {
    position: absolute;
    width: 26px;
    height: 26px;
    border: 0 solid rgba(0, 169, 179, 0.55);
  }

  .corner-tl { top: 0; left: 0; border-top-width: 1px; border-left-width: 1px; }
  .corner-tr { top: 0; right: 0; border-top-width: 1px; border-right-width: 1px; }
  .corner-bl { bottom: 0; left: 0; border-bottom-width: 1px; border-left-width: 1px; }
  .corner-br { bottom: 0; right: 0; border-bottom-width: 1px; border-right-width: 1px; }
}

.brand-inner {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  max-width: 460px;
  padding: 48px clamp(40px, 6vw, 88px);
}

.brand-logo {
  width: 60px;
  height: 60px;
  margin-bottom: 26px;
  border-radius: 16px;
  background: linear-gradient(135deg, var(--ga-accent), var(--ga-brand));
  box-shadow: var(--ga-glow);
  color: #fff;
  font-size: 28px;
  font-weight: 700;
  line-height: 60px;
  text-align: center;
}

.brand-title {
  margin: 0;
  font-size: 34px;
  font-weight: 700;
  color: #fff;
  letter-spacing: 3px;
}

// 标题下的一线品牌渐变：青色在深底上比浅底更亮一档
.brand-title::after {
  content: '';
  display: block;
  width: 46px;
  height: 3px;
  margin-top: 14px;
  border-radius: 2px;
  background: linear-gradient(90deg, var(--ga-accent), rgba(0, 169, 179, 0));
}

.brand-subtitle {
  margin: 12px 0 0;
  font-size: 14px;
  letter-spacing: 1px;
  color: rgba(255, 255, 255, 0.62);
}

// 装饰状态行：等宽字体 + 青色脉冲点的遥测语气；只是氛围，不承载信息
.brand-status {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  margin-top: 30px;
  padding: 8px 14px;
  border: 1px solid rgba(0, 169, 179, 0.28);
  border-radius: 4px;
  background: rgba(0, 169, 179, 0.06);
  font-family: var(--ga-font-mono);
  font-size: 11px;
  letter-spacing: 0.22em;
  color: rgba(255, 255, 255, 0.58);
}

.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--ga-accent);
  box-shadow: 0 0 8px color-mix(in oklab, var(--ga-accent) 70%, transparent);
  animation: status-pulse 2.4s ease-in-out infinite;
}

@keyframes status-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.4; }
}

// ── 右表单区：浅色锚定面 ────────────────────────────────────────────
// 冷白渐变（--ga-anchor 锚定令牌）铺底，品牌双色径向光斑给浅面注入活力，
// ::before 画蓝图网格（中心淡出）。表单卡独立于装饰层。
.form-pane {
  position: relative;
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 32px 24px;
  background:
    radial-gradient(ellipse 60% 50% at 18% 20%, rgba(0, 169, 179, 0.14) 0%, transparent 70%),
    radial-gradient(ellipse 50% 40% at 85% 75%, rgba(62, 164, 236, 0.18) 0%, transparent 70%),
    linear-gradient(160deg, var(--ga-anchor) 0%, var(--ga-anchor-deep) 100%);

  // 蓝图网格：24px 方格，径向蒙版让中心格淡出，只保留视野边缘的图纸感
  &::before {
    content: '';
    position: absolute;
    inset: 0;
    background-image:
      linear-gradient(var(--ga-grid-line) 1px, transparent 1px),
      linear-gradient(90deg, var(--ga-grid-line) 1px, transparent 1px);
    background-size: 24px 24px;
    -webkit-mask-image: radial-gradient(ellipse at center, transparent 0%, #000 70%);
    mask-image: radial-gradient(ellipse at center, transparent 0%, #000 70%);
    pointer-events: none;
  }
}

// ── 表单面板：白色玻璃卡 ───────────────────────────────────────────
// 粒子网留在左侧深色面板里；这张卡靠锚定面网格与光斑衬出玻璃感。
.login-card {
  position: relative;
  width: 400px;
  max-width: 100%;
  padding: 34px 34px 24px;
  background: linear-gradient(168deg, rgba(255, 255, 255, 0.92) 0%, rgba(255, 255, 255, 0.84) 100%);
  -webkit-backdrop-filter: blur(16px) saturate(1.2);
  backdrop-filter: blur(16px) saturate(1.2);
  border: 1px solid rgba(255, 255, 255, 0.9);
  border-radius: 18px;
  box-shadow: 0 24px 64px rgba(15, 30, 55, 0.14), 0 2px 8px rgba(15, 30, 55, 0.06);
  overflow: hidden;

  // 卡内控件锁定浅色皮肤：面板是固定的白玻璃，墨水与边框也是固定的，
  // 不跟随明暗主题翻转——登录页是全站唯一固定配色的面
  :deep(.el-input) {
    --el-input-bg-color: #ffffff;
    --el-input-border-color: #d3dae3;
    --el-input-hover-border-color: #b9c5d6;
    --el-input-focus-border-color: var(--ga-brand);
    --el-input-text-color: rgba(15, 30, 55, 0.88);
    --el-input-placeholder-color: rgba(15, 30, 55, 0.45);
    --el-input-icon-color: rgba(15, 30, 55, 0.45);
  }

  // 焦点时外圈一枚品牌辉光：白底上输入框被选中的信号
  :deep(.el-input__wrapper.is-focus) {
    box-shadow: 0 0 0 1px var(--ga-brand) inset, 0 0 12px color-mix(in oklab, var(--ga-brand) 22%, transparent);
  }

  // 品牌腰带：卡顶 3px 流动渐变（accent→brand→accent），整卡唯一的
  // 持续 CSS 动画
  &::before {
    content: '';
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
    height: 3px;
    background: linear-gradient(90deg, var(--ga-accent), var(--ga-brand), var(--ga-accent));
    background-size: 200% 100%;
    animation: login-bar-flow 6s linear infinite;
  }
}

@keyframes login-bar-flow {
  to {
    background-position: 200% 0;
  }
}

// 入场编排：深色面板从左滑入，卡片随后上浮，同一收势曲线
.brand-pane {
  animation: pane-slide-in 0.7s var(--ga-ease-out) both;
}

.login-card {
  animation: login-rise-in 0.8s var(--ga-ease-out) 0.15s both;
}

@keyframes pane-slide-in {
  from {
    opacity: 0;
    transform: translateX(-36px);
  }

  to {
    opacity: 1;
    transform: none;
  }
}

@keyframes login-rise-in {
  from {
    opacity: 0;
    transform: translateY(24px) scale(0.98);
  }

  to {
    opacity: 1;
    transform: none;
  }
}

.captcha-row {
  display: flex;
  gap: 10px;
  width: 100%;
  align-items: center;

  .el-input {
    flex: 1;
  }
}

// 验证码槽：深色描边芯片；验证码图片本身是浅底的，垫一块白底圆角
// 让它读成「嵌进来的票根」而不是「忘了配色的补丁」
.captcha-wrap {
  flex-shrink: 0;
  width: 128px;
  height: 40px;
  padding: 0;
  border: 1px solid #d3dae3;
  border-radius: var(--el-border-radius-base);
  background: #f5f7fa;
  cursor: pointer;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;

  &:hover {
    border-color: var(--ga-brand);
  }

  .captcha-img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    background: #fff;
    border-radius: 5px;
  }
}

.pwd-toggle {
  cursor: pointer;
  color: rgba(15, 30, 55, 0.45);

  &:hover {
    color: rgba(15, 30, 55, 0.75);
  }
}

.login-btn {
  width: 100%;
  margin-top: 4px;
  letter-spacing: 6px;
  font-size: 15px;
  // 品牌双色渐变，悬停上浮一线、微提亮——登录页唯一的「按下去有回应」
  // 的大按钮
  border: none;
  background: linear-gradient(135deg, var(--ga-accent) 0%, var(--ga-brand) 100%);
  transition: transform 0.15s var(--ga-ease), box-shadow 0.15s var(--ga-ease), filter 0.15s var(--ga-ease);

  &:hover,
  &:focus {
    background: linear-gradient(135deg, var(--ga-accent) 0%, var(--ga-brand) 100%);
    transform: translateY(-1px);
    filter: brightness(1.06);
  }

  &:active {
    transform: none;
    filter: none;
  }
}

// 聚光投影单独抬特异度：element-plus.scss 给所有 primary 按钮盖
// --ga-shadow-brand（.el-button--primary:not(...):not(...) 是 0,3,0），
// scoped 的 .login-btn 只有 0,2,0 会被盖掉；登录主按钮要更外扩的
// 聚光，:deep 编译成 .login-card[data-v] .el-button--primary.login-btn
//（0,4,0）才压得过，悬停态 0,5,0 同理。
.login-card :deep(.el-button--primary.login-btn) {
  box-shadow: 0 8px 24px color-mix(in oklab, var(--ga-brand) 45%, transparent);

  &:hover,
  &:focus {
    box-shadow: 0 12px 30px color-mix(in oklab, var(--ga-brand) 52%, transparent);
  }
}

.login-tip {
  margin: 18px 0 0;
  text-align: center;
  font-size: 12px;
  color: #a3adb8;
}

// 窄屏：分屏折叠成上下——深色面板缩成顶部横向 band（logo + 文案一行），
// 粒子与网格在 band 内继续，HUD 角括号与状态行让位；表单卡占满剩余宽度。
// 手机端 e2e 断言此断点下无纵向滚动、提交按钮在视口内。
@media (max-width: 860px) {
  .login-page {
    flex-direction: column;
  }

  .brand-pane {
    flex: none;
    min-width: 0;
    animation-name: login-rise-in;
  }

  .brand-frame,
  .brand-status {
    display: none;
  }

  .brand-inner {
    flex-direction: row;
    align-items: center;
    gap: 14px;
    max-width: 400px;
    width: 100%;
    margin: 0 auto;
    padding: 16px 20px;
  }

  .brand-logo {
    width: 44px;
    height: 44px;
    margin-bottom: 0;
    border-radius: 12px;
    font-size: 20px;
    line-height: 44px;
    flex-shrink: 0;
  }

  // 标题/副标题收回一列，占满 logo 右侧的剩余宽度，长名自然换行
  .brand-copy {
    flex: 1;
    min-width: 0;
  }

  .brand-title::after {
    display: none;
  }

  .brand-title {
    margin: 0;
    font-size: 20px;
    letter-spacing: 2px;
  }

  .brand-subtitle {
    margin-top: 3px;
    font-size: 12px;
  }

  .form-pane {
    padding: 24px 18px;
  }

  .lang-switch {
    top: 12px;
    right: 16px;
  }

  .login-card {
    padding: 28px 22px 20px;
  }
}

@media (max-width: 480px) {
  .login-card {
    padding: 24px 18px 18px;
  }
}

// 降级出口：系统要求减弱动态效果时，腰带流光、脉冲点、入场动画全部
// 静止；粒子场组件内部同样只画一帧静网。
@media (prefers-reduced-motion: reduce) {

  .brand-pane,
  .login-card,
  .login-card::before,
  .status-dot {
    animation: none;
  }
}
</style>
