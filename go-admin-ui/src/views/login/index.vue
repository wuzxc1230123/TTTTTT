<template>
  <div class="login-page">
    <lang-select id="lang-select" class="lang-switch" />

    <div class="login-card">
      <div class="brand">
        <div class="brand-logo">AI</div>
        <h1 class="brand-title">{{ appName }}</h1>
        <p class="brand-subtitle">{{ $t('login.subtitle') }}</p>
      </div>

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

export default {
  name: 'LoginPage',
  components: { LangSelect },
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
    } else if (!this.loginForm.password) {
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
// 深海锚点背景:海军蓝 160° 渐变打底,两个品牌系径向光斑让暗面有纵深,
// ::before 画蓝图网格(中心淡出),::after 画三层漂移波浪。装饰全部在
// 伪元素与背景层,模板零改动;reduced-motion 与窄屏下全部静止/收起。
.login-page {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  background:
    radial-gradient(ellipse 60% 50% at 18% 20%, rgba(19, 194, 194, 0.16) 0%, transparent 70%),
    radial-gradient(ellipse 50% 40% at 85% 75%, rgba(22, 104, 220, 0.38) 0%, transparent 70%),
    linear-gradient(160deg, var(--ga-navy) 0%, var(--ga-navy-deep) 100%);
  position: relative;
  overflow: hidden;

  // 蓝图网格:24px 方格,径向蒙版让中心格淡出,只保留视野边缘的图纸感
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

  // 三层波浪:同一波形的三个 data-URI,靠各自的 fill-opacity 和漂移速度
  // 拉出远近;一层顺行两层逆行,海面才有对冲的层次
  &::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 180px;
    pointer-events: none;
    background-image:
      url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1200 120' preserveAspectRatio='none'%3E%3Cpath d='M0,60 C150,110 350,10 600,60 C850,110 1050,10 1200,60 L1200,120 L0,120 Z' fill='%23ffffff' fill-opacity='0.10'/%3E%3C/svg%3E"),
      url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1200 120' preserveAspectRatio='none'%3E%3Cpath d='M0,60 C150,110 350,10 600,60 C850,110 1050,10 1200,60 L1200,120 L0,120 Z' fill='%2313c2c2' fill-opacity='0.10'/%3E%3C/svg%3E"),
      url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1200 120' preserveAspectRatio='none'%3E%3Cpath d='M0,60 C150,110 350,10 600,60 C850,110 1050,10 1200,60 L1200,120 L0,120 Z' fill='%23ffffff' fill-opacity='0.16'/%3E%3C/svg%3E");
    background-repeat: repeat-x;
    background-position: 0 100%, 0 100%, 0 100%;
    background-size: 1200px 100%, 1000px 100%, 1400px 100%;
    animation: login-wave-drift 30s linear infinite;
  }
}

@keyframes login-wave-drift {
  from {
    background-position: 0 100%, 0 100%, 0 100%;
  }

  to {
    background-position: -1200px 100%, 1000px 100%, -1400px 100%;
  }
}

.lang-switch {
  position: absolute;
  top: 16px;
  right: 24px;
  z-index: 10;
}

.login-card {
  position: relative;
  z-index: 1;
  width: 420px;
  max-width: calc(100vw - 32px);
  padding: 40px 36px 28px;
  background: #fff;
  border-radius: 18px;
  overflow: hidden;
  box-shadow: 0 30px 80px rgba(0, 0, 0, 0.38), 0 2px 8px rgba(0, 0, 0, 0.12);

  // 卡面固定白底,卡内控件锁定浅色皮肤:暗色配色下 EP 的暗色变量会把
  // 黑底白字的输入框带进白卡。EP 在 .el-input 类上直接声明这组输入变量
  // (直接声明优先于祖先的继承),所以必须在卡的作用域里以更高特异度
  // 打回 .el-input 上。墨水用字面值而非 --ga-text-*——后者在暗色主题下
  // 是白阶,会把白字带进白卡;卡是固定的,墨水也是固定的。
  :deep(.el-input) {
    --el-input-bg-color: #ffffff;
    --el-input-border-color: #d3dae3;
    --el-input-hover-border-color: #b9c5d6;
    --el-input-focus-border-color: var(--ga-brand);
    --el-input-text-color: rgba(15, 30, 55, 0.88);
    --el-input-placeholder-color: rgba(15, 30, 55, 0.45);
    --el-input-icon-color: rgba(15, 30, 55, 0.45);
  }

  // 品牌腰带:卡顶 4px 流动渐变(accent→brand→accent),整卡唯一的
  // 持续动画,是这张卡在暗面上被记住的方式
  &::before {
    content: '';
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
    height: 4px;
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

.brand {
  text-align: center;
  margin-bottom: 28px;
}

.brand-logo {
  width: 56px;
  height: 56px;
  margin: 0 auto 14px;
  border-radius: 14px;
  background: linear-gradient(135deg, var(--ga-accent), var(--ga-brand));
  box-shadow: var(--ga-shadow-brand);
  color: #fff;
  font-size: 26px;
  font-weight: 700;
  line-height: 56px;
}

.brand-title {
  margin: 0 0 6px;
  font-size: 24px;
  font-weight: 600;
  color: #1f2d3d;
  letter-spacing: 2px;
}

.brand-subtitle {
  margin: 0;
  font-size: 13px;
  color: #8a97a8;
}

// 入场编排:品牌区先落,卡片随后上浮,同一收势曲线(ease-out 轻落定)
.brand,
.login-card {
  animation: login-rise-in 0.8s var(--ga-ease-out) both;
}

.brand {
  animation-delay: 0.05s;
}

.login-card {
  animation-delay: 0.2s;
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

.captcha-wrap {
  flex-shrink: 0;
  width: 128px;
  height: 40px;
  padding: 0;
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  background: #f5f7fa;
  cursor: pointer;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;

  &:hover {
    border-color: var(--el-color-primary);
  }

  .captcha-img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
}

.pwd-toggle {
  cursor: pointer;
}

.login-btn {
  width: 100%;
  margin-top: 4px;
  letter-spacing: 6px;
  font-size: 15px;
  // 登录是全站唯一的大按钮:品牌双色渐变 + 彩色投影,悬停上浮一线
  border: none;
  background: linear-gradient(135deg, var(--ga-brand) 0%, var(--ga-navy) 100%);
  box-shadow: 0 8px 20px color-mix(in oklab, var(--ga-brand) 32%, transparent);
  transition: transform 0.15s var(--ga-ease), box-shadow 0.15s var(--ga-ease);

  &:hover {
    background: linear-gradient(135deg, var(--ga-brand) 0%, var(--ga-navy) 100%);
    transform: translateY(-1px);
    box-shadow: 0 12px 26px color-mix(in oklab, var(--ga-brand) 38%, transparent);
  }
}

.login-tip {
  margin: 18px 0 0;
  text-align: center;
  font-size: 12px;
  color: #a3adb8;
}

@media (max-width: 480px) {
  .login-card {
    padding: 32px 22px 22px;
  }
}

// 降级出口:系统要求减弱动态效果时,波浪漂移、腰带流光、入场动画全部
// 静止;窄屏上波浪层也收掉,给表单让出纵向空间。
@media (prefers-reduced-motion: reduce) {

  .login-page::after,
  .login-card::before,
  .brand,
  .login-card {
    animation: none;
  }
}

@media (max-width: 860px) {
  .login-page::after {
    display: none;
  }
}
</style>
