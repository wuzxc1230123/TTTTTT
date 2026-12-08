<template>
  <el-dialog
    v-model="visible"
    :title="t('nasub.upstreamGrants.title')"
    width="560px"
    :close-on-click-modal="false"
    append-to-body
  >
    <div class="grants-hint">{{ t('nasub.upstreamGrants.hint') }}</div>

    <div class="grants-add">
      <el-input
        v-model="host"
        :placeholder="t('nasub.upstreamGrants.hostPh')"
        class="host-input"
        clearable
        @keyup.enter="add"
      />
      <el-input
        v-model="note"
        :placeholder="t('nasub.upstreamGrants.notePh')"
        class="note-input"
        clearable
        @keyup.enter="add"
      />
      <el-button type="primary" :loading="saving" :disabled="!host.trim()" @click="add">
        {{ t('common.add') }}
      </el-button>
    </div>

    <el-table v-loading="loading" :data="grants" size="small" class="grants-table">
      <el-table-column prop="host" label="Host" min-width="180" show-overflow-tooltip />
      <el-table-column :label="t('nasub.upstreamGrants.note')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ row.note || '—' }}</template>
      </el-table-column>
      <el-table-column :label="t('nasub.upstreamGrants.actions')" width="70" align="center">
        <template #default="{ row }">
          <el-popconfirm :title="t('nasub.upstreamGrants.revokeConfirm', { host: row.host })" @confirm="remove(row)">
            <template #reference>
              <el-button size="small" type="danger" link>{{ t('common.delete') }}</el-button>
            </template>
          </el-popconfirm>
        </template>
      </el-table-column>
    </el-table>

    <template #footer>
      <el-button @click="visible = false">{{ t('common.dialogCancel') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
/**
 * 上游域名特批弹窗（方案决策点 D5，后台）：管理员逐 host 登记 Azure / AWS
 * 官方域之外的上游地址，事由随行；撤销即收回。特批只放宽「官方域」白名单
 * ——供应商粘贴地址的走私语法与内网/回环拒绝原样生效，这两层在服务端，这
 * 里只是名单的管理面。授予与撤销都写审计（channel.upstream_grant / revoke）。
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listUpstreamGrants, grantUpstreamHost, revokeUpstreamHost, type UpstreamGrant } from '@/api/nasub'

defineOptions({ name: 'UpstreamGrantsDialog' })

const visible = defineModel<boolean>('visible')
const { t } = useI18n()

const grants = ref<UpstreamGrant[]>([])
const loading = ref(false)
const saving = ref(false)
const host = ref('')
const note = ref('')

// 打开即拉清单（el-dialog 的 @open 在过渡桩下不发，与既有弹窗同一 watch 口径）。
watch(visible, v => {
  if (v) void load()
})

async function load() {
  loading.value = true
  try {
    const res = await listUpstreamGrants()
    grants.value = res.data ?? []
  } finally {
    loading.value = false
  }
}

async function add() {
  const h = host.value.trim()
  if (!h) return
  saving.value = true
  try {
    await grantUpstreamHost(h, note.value.trim())
    host.value = ''
    note.value = ''
    await load()
  } finally {
    saving.value = false
  }
}

async function remove(row: UpstreamGrant) {
  await revokeUpstreamHost(row.id)
  await load()
}

</script>

<style lang="scss" scoped>
.grants-hint {
  margin-bottom: 10px;
  color: var(--ga-text-3);
  font-size: 12px;
  line-height: 1.6;
}

.grants-add {
  display: flex;
  gap: 8px;
  margin-bottom: 10px;

  .host-input {
    flex: 0 0 220px;
  }

  .note-input {
    flex: 1;
  }
}

.grants-table {
  width: 100%;
}
</style>
