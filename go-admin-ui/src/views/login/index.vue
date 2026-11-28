<template>
  <div class="login-page">
    <lang-select id="lang-select" class="lang-switch" />

    <div class="login-card">
      <div class="brand">
        <div class="brand-logo">AI</div>
        <h1 class="brand-title">AI 供应商系统</h1>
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
        document.title = ret.sys_app_name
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
.login-page {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, #0f2b46 0%, #1c4e80 55%, #2a6db5 100%);
  position: relative;
  overflow: hidden;

  &::before {
    content: '';
    position: absolute;
    width: 560px;
    height: 560px;
    border-radius: 50%;
    background: rgba(255, 255, 255, 0.05);
    top: -180px;
    right: -120px;
  }

  &::after {
    content: '';
    position: absolute;
    width: 420px;
    height: 420px;
    border-radius: 50%;
    background: rgba(255, 255, 255, 0.04);
    bottom: -160px;
    left: -100px;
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
  width: 400px;
  max-width: calc(100vw - 32px);
  padding: 40px 36px 28px;
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 16px 48px rgba(9, 30, 66, 0.35);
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
  background: linear-gradient(135deg, #1c4e80, #2a6db5);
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
</style>
