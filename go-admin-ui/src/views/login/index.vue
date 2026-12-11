<template>
  <div class="login-page">
    <lang-select id="lang-select" class="lang-switch" />

    <!-- 粒子背板：科技感的动层，铺在网格与光斑之上、舞台之下 -->
    <particle-field />

    <div class="login-stage">
      <!-- 品牌区：桌面在表单左侧讲述「这是什么」，窄屏折到表单上方 -->
      <section class="brand-pane">
        <div class="brand-logo">AI</div>
        <div class="brand-copy">
          <h1 class="brand-title">{{ appName }}</h1>
          <p class="brand-subtitle">{{ $t('login.subtitle') }}</p>
        </div>
      </section>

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
    </div>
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
// 晨光底色：冷白渐变铺底，品牌双色（青/蓝）径向光斑给浅面注入活力，
// ::before 画蓝图网格（中心淡出）。动层交给 ParticleField 的粒子网。
// 装饰全部在背景层与独立组件里，表单结构零耦合；reduced-motion 下
// 粒子静止、动画全停。
.login-page {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  background:
    radial-gradient(ellipse 60% 50% at 18% 20%, rgba(0, 169, 179, 0.14) 0%, transparent 70%),
    radial-gradient(ellipse 50% 40% at 85% 75%, rgba(62, 164, 236, 0.18) 0%, transparent 70%),
    linear-gradient(160deg, #f2f8fd 0%, #eef8f8 100%);
  position: relative;
  overflow: hidden;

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

.lang-switch {
  position: absolute;
  top: 16px;
  right: 24px;
  z-index: 10;
}

// 舞台：桌面左品牌右表单，间距随视口呼吸；窄屏折成单列
.login-stage {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: clamp(48px, 7vw, 112px);
  width: 100%;
  padding: 32px 24px;
}

// ── 品牌区 ────────────────────────────────────────────────────────
.brand-pane {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  max-width: 420px;
  color: #1f2d3d;
}

.brand-logo {
  width: 60px;
  height: 60px;
  margin-bottom: 22px;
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
  font-size: 30px;
  font-weight: 700;
  color: #1f2d3d;
  letter-spacing: 3px;
}

// 标题下的一线品牌渐变：给标题和副标题之间一个结构锚点，不引入新内容
.brand-title::after {
  content: '';
  display: block;
  width: 44px;
  height: 3px;
  margin-top: 12px;
  border-radius: 2px;
  background: linear-gradient(90deg, var(--ga-accent), transparent);
}

.brand-subtitle {
  margin: 12px 0 0;
  font-size: 14px;
  letter-spacing: 1px;
  color: rgba(15, 30, 55, 0.6);
}

// ── 表单面板：白色玻璃卡 ───────────────────────────────────────────
// 粒子网从卡后透过来被 blur 染成淡淡的色雾——玻璃感来自「看得见背后在动」。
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
  // 持续 CSS 动画，是这张卡在粒子海里被记住的方式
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

// 入场编排：品牌区先落，面板随后上浮，同一收势曲线（ease-out 轻落定）
.brand-pane,
.login-card {
  animation: login-rise-in 0.8s var(--ga-ease-out) both;
}

.brand-pane {
  animation-delay: 0.05s;
}

.login-card {
  animation-delay: 0.18s;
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

// 窄屏：折成单列——品牌区缩成一行（logo + 文案），面板占满剩余宽度。
// 手机端 e2e 断言此断点下无纵向滚动、提交按钮在视口内。
@media (max-width: 860px) {
  .login-stage {
    flex-direction: column;
    gap: 22px;
    padding: 24px 18px;
  }

  .brand-pane {
    flex-direction: row;
    align-items: center;
    gap: 14px;
    max-width: 400px;
    width: 100%;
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

  .login-card {
    padding: 28px 22px 20px;
  }
}

@media (max-width: 480px) {
  .login-card {
    padding: 24px 18px 18px;
  }
}

// 降级出口：系统要求减弱动态效果时，腰带流光、入场动画全部静止；
// 粒子场组件内部同样只画一帧静网。
@media (prefers-reduced-motion: reduce) {

  .login-card::before,
  .brand-pane,
  .login-card {
    animation: none;
  }
}
</style>
