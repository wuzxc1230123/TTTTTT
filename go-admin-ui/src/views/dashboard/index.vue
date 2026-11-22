<template>
  <div class="dashboard-container">
    <el-card shadow="never" class="welcome-card">
      <div class="welcome-header">
        <el-avatar :size="56" class="welcome-avatar">{{ avatarText }}</el-avatar>
        <div class="welcome-text">
          <h2 class="welcome-title">{{ greeting }}，{{ displayName }}</h2>
          <p class="welcome-desc">{{ $t(isSupplier ? 'dashboard.home.welcomeSupplier' : 'dashboard.home.welcomeAdmin') }}</p>
        </div>
      </div>
    </el-card>

    <!-- Supplier: the workspace shortcuts. -->
    <template v-if="isSupplier">
      <h3 class="section-title">{{ $t('dashboard.home.sectionWorkspace') }}</h3>
      <el-row :gutter="16" class="shortcut-row">
        <el-col v-for="s in portalShortcuts" :key="s.path" :xs="24" :sm="12" :md="8">
          <el-card shadow="hover" class="shortcut-card" @click="$router.push(s.path)">
            <div class="shortcut-body">
              <el-icon :size="30" class="shortcut-icon"><component :is="s.icon" /></el-icon>
              <div class="shortcut-info">
                <div class="shortcut-title">{{ $t(s.titleKey) }}</div>
                <div class="shortcut-desc">{{ $t(s.descKey) }}</div>
              </div>
            </div>
          </el-card>
        </el-col>
      </el-row>
    </template>

    <!-- Admin: the module's pages and the system pages. -->
    <template v-else>
      <h3 class="section-title">{{ $t('dashboard.home.sectionNasub') }}</h3>
      <el-row :gutter="16" class="shortcut-row">
        <el-col v-for="s in nasubShortcuts" :key="s.path" :xs="24" :sm="12" :md="8">
          <el-card shadow="hover" class="shortcut-card" @click="$router.push(s.path)">
            <div class="shortcut-body">
              <el-icon :size="30" class="shortcut-icon"><component :is="s.icon" /></el-icon>
              <div class="shortcut-info">
                <div class="shortcut-title">{{ $t(s.titleKey) }}</div>
                <div class="shortcut-desc">{{ $t(s.descKey) }}</div>
              </div>
            </div>
          </el-card>
        </el-col>
      </el-row>

      <h3 class="section-title">{{ $t('dashboard.home.sectionSystem') }}</h3>
      <el-row :gutter="16" class="shortcut-row">
        <el-col v-for="s in sysShortcuts" :key="s.path" :xs="24" :sm="12" :md="8">
          <el-card shadow="hover" class="shortcut-card" @click="$router.push(s.path)">
            <div class="shortcut-body">
              <el-icon :size="30" class="shortcut-icon"><component :is="s.icon" /></el-icon>
              <div class="shortcut-info">
                <div class="shortcut-title">{{ $t(s.titleKey) }}</div>
                <div class="shortcut-desc">{{ $t(s.descKey) }}</div>
              </div>
            </div>
          </el-card>
        </el-col>
      </el-row>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Box, Connection, User, Avatar, Menu, Document, Money, Tickets
} from '@element-plus/icons-vue'

import { useUserStore } from '@/stores/user'

/**
 * The home page, by role: an admin gets the module's and the system's
 * shortcuts, a supplier the workspace's. Deliberately nothing else — the
 * old usage board (stats/chart) is gone, so no role lands on numbers they
 * would rather not have others glance at.
 */
defineOptions({ name: 'Dashboard' })

const { t } = useI18n()
const store = useUserStore()

const ADMIN_ROLES = ['admin', 'nasub_super', 'nasub_admin']
const isAdmin = computed(() => (store.roles || []).some(r => ADMIN_ROLES.includes(r)))
const isSupplier = computed(() => !isAdmin.value && (store.roles || []).includes('nasub_portal'))

const displayName = computed(() => store.name || 'User')
const avatarText = computed(() => {
  const name = displayName.value
  return name ? name.slice(0, 1).toUpperCase() : 'U'
})
const greeting = computed(() => t(`dashboard.home.g${greetHour()}`))

function greetHour() {
  const h = new Date().getHours()
  if (h < 6) return 'Night'
  if (h < 9) return 'Morning'
  if (h < 12) return 'AM'
  if (h < 14) return 'Noon'
  if (h < 18) return 'PM'
  return 'Evening'
}

interface Shortcut {
  titleKey: string
  descKey: string
  path: string
  icon: unknown
}

const nasubShortcuts: Shortcut[] = [
  { titleKey: 'dashboard.home.scPools', descKey: 'dashboard.home.scPoolsDesc', path: '/nasub/pools', icon: Box },
  { titleKey: 'dashboard.home.scChannels', descKey: 'dashboard.home.scChannelsDesc', path: '/nasub/admin/channels', icon: Connection },
  { titleKey: 'dashboard.home.scUsers', descKey: 'dashboard.home.scUsersDesc', path: '/nasub/users', icon: User },
  { titleKey: 'dashboard.home.scLogs', descKey: 'dashboard.home.scLogsDesc', path: '/nasub/admin/logs', icon: Document },
  { titleKey: 'dashboard.home.scSettleLog', descKey: 'dashboard.home.scSettleLogDesc', path: '/nasub/settlement-log', icon: Money }
]

const sysShortcuts: Shortcut[] = [
  { titleKey: 'dashboard.home.scSysUser', descKey: 'dashboard.home.scSysUserDesc', path: '/admin/sys-user', icon: User },
  { titleKey: 'dashboard.home.scSysRole', descKey: 'dashboard.home.scSysRoleDesc', path: '/admin/sys-role', icon: Avatar },
  { titleKey: 'dashboard.home.scSysMenu', descKey: 'dashboard.home.scSysMenuDesc', path: '/admin/sys-menu', icon: Menu },
  { titleKey: 'dashboard.home.scOperLog', descKey: 'dashboard.home.scOperLogDesc', path: '/admin/sys-oper-log', icon: Document },
  { titleKey: 'dashboard.home.scLoginLog', descKey: 'dashboard.home.scLoginLogDesc', path: '/admin/sys-login-log', icon: Tickets }
]

const portalShortcuts: Shortcut[] = [
  { titleKey: 'dashboard.home.scMyChannels', descKey: 'dashboard.home.scMyChannelsDesc', path: '/portal/channels', icon: Connection },
  { titleKey: 'dashboard.home.scPortalLogs', descKey: 'dashboard.home.scPortalLogsDesc', path: '/portal/logs', icon: Document },
  { titleKey: 'dashboard.home.scPortalSettle', descKey: 'dashboard.home.scPortalSettleDesc', path: '/portal/settlements', icon: Money }
]
</script>

<style lang="scss" scoped>
.dashboard-container {
  padding: 16px;
}

.welcome-card {
  margin-bottom: 16px;

  :deep(.el-card__body) {
    padding: 24px;
  }
}

.welcome-header {
  display: flex;
  align-items: center;
  gap: 18px;
}

.welcome-avatar {
  background: linear-gradient(135deg, #1c4e80, #2a6db5);
  color: #fff;
  font-size: 22px;
  font-weight: 600;
  flex-shrink: 0;
}

.welcome-title {
  margin: 0 0 6px;
  font-size: 20px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.welcome-desc {
  margin: 0;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}

.section-title {
  margin: 4px 0 12px;
  font-size: 15px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.shortcut-row {
  margin-bottom: 16px;

  .el-col {
    margin-bottom: 16px;
  }
}

.shortcut-card {
  cursor: pointer;
  transition: transform 0.2s;
  border-radius: 10px;

  &:hover {
    transform: translateY(-3px);
  }

  :deep(.el-card__body) {
    padding: 20px;
  }
}

.shortcut-body {
  display: flex;
  align-items: center;
  gap: 16px;
}

.shortcut-icon {
  color: var(--el-color-primary);
  flex-shrink: 0;
}

.shortcut-title {
  font-size: 15px;
  font-weight: 600;
  color: var(--el-text-color-primary);
  margin-bottom: 4px;
}

.shortcut-desc {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
