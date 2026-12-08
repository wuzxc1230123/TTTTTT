<template>
  <!-- 停用分组/模板的确认弹窗（渠道分组页与模板面板共用）：把「名下还有多少
       渠道在跑」摆出来——停用本身只挡新上号、不动这些渠道——并给出可选的
       级联停用（勾选确认后才做；不勾 = 维持现状）。 -->
  <el-dialog
    v-model="visible"
    :title="$t('nasub.disable.title')"
    width="720px"
    top="6vh"
    append-to-body
    :close-on-click-modal="false"
    class="ga-dlg"
  >
    <p class="disable-lead">{{ $t('nasub.disable.lead') }}</p>
    <el-table v-loading="loading" :data="rows" size="small">
      <el-table-column :label="$t('nasub.disable.target')" min-width="220" show-overflow-tooltip>
        <template #default="{ row }">{{ row.name }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.disable.channels')" width="96" align="right">
        <template #default="{ row }">{{ row.impact ? row.impact.channels : '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.disable.pools')" width="72" align="right">
        <template #default="{ row }">{{ row.impact ? row.impact.pools : '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.disable.supplies')" width="72" align="right">
        <template #default="{ row }">{{ row.impact ? row.impact.supplies : '—' }}</template>
      </el-table-column>
      <el-table-column :label="$t('nasub.disable.owners')" width="80" align="right">
        <template #default="{ row }">{{ row.impact ? row.impact.owners : '—' }}</template>
      </el-table-column>
    </el-table>
    <p v-if="firstError" class="impact-error">{{ $t('nasub.disable.impactFail', { msg: firstError }) }}</p>
    <div v-if="settled && total.channels === 0" class="form-hint">{{ $t('nasub.disable.none') }}</div>
    <el-checkbox v-else v-model="cascade" :disabled="!canCascade" class="disable-cascade">
      {{ $t('nasub.disable.cascade', { n: total.channels }) }}
    </el-checkbox>
    <div class="form-hint">{{ $t('nasub.disable.keepHint') }}</div>
    <div v-if="cascade" class="form-hint">{{ $t('nasub.disable.cascadeHint') }}</div>
    <div v-if="cascade && total.managed > 0" class="form-hint">{{ $t('nasub.disable.managedHint', { n: total.managed }) }}</div>
    <template #footer>
      <el-button @click="visible = false">{{ $t('common.dialogBack') }}</el-button>
      <el-button type="danger" :loading="running" :disabled="loading || rows.length === 0" @click="run">
        {{ $t('nasub.disable.confirm') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onDeactivated, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'

import {
  getDisableImpact, runDisableCascade, setChannelGroupStatus, setTemplateStatus,
  type DisableDone, type DisableImpact, type DisableTarget
} from '@/api/nasub'

/**
 * 停用分组/模板的确认弹窗。打开时逐个读影响面（名下仍在跑的渠道、站点、
 * 批次、供应商），操作者看清楚了再确认：不勾级联 = 只挡新上号，存量渠道照
 * 常（与停用开关原有行为一致）；勾了才把在跑渠道逐条落成停用意图（站点由
 * 推送服务收敛）。影响面读不到的对象仍可停用，但不给级联——看不清影响范围
 * 的事不做。确认后对外发 done，调用方据此回读列表。
 */
const props = defineProps<{ targets: DisableTarget[] }>()
const emit = defineEmits<{ done: [] }>()
const visible = defineModel<boolean>('visible', { default: false })

// 宿主页面被 keep-alive 缓存：开着弹窗时按浏览器后退，页面停用了，挂在
// body 上的弹窗却会留在下一个页面上。页面一停用就收起，下次进来重新确认。
onDeactivated(() => {
  visible.value = false
})

const { t } = useI18n()

// 影响面读不到的对象留 impact = null：表里画 —，且不参与级联
interface ImpactRow extends DisableTarget {
  impact: DisableImpact | null
  error: string
}
const rows = ref<ImpactRow[]>([])
const loading = ref(false)
const running = ref(false)
const cascade = ref(false)

const settled = computed(() => rows.value.length > 0 && rows.value.every(r => r.impact))
const total = computed(() => rows.value.reduce(
  (sum, r) => ({
    channels: sum.channels + (r.impact?.channels ?? 0),
    pools: sum.pools + (r.impact?.pools ?? 0),
    supplies: sum.supplies + (r.impact?.supplies ?? 0),
    owners: sum.owners + (r.impact?.owners ?? 0),
    managed: sum.managed + (r.impact?.managed ?? 0)
  }),
  { channels: 0, pools: 0, supplies: 0, owners: 0, managed: 0 }
))
const canCascade = computed(() => settled.value && total.value.channels > 0)
const firstError = computed(() => rows.value.find(r => r.error)?.error ?? '')

const messageOf = (e: unknown) => (e as Error)?.message || String(e)

watch(visible, async v => {
  if (!v) return
  cascade.value = false
  rows.value = props.targets.map(tg => ({ ...tg, impact: null, error: '' }))
  loading.value = true
  try {
    await Promise.all(rows.value.map(async row => {
      try {
        row.impact = (await getDisableImpact(row.kind, row.id)).data ?? null
      } catch(e) {
        row.error = messageOf(e)
      }
    }))
  } finally {
    loading.value = false
  }
})

const run = async() => {
  running.value = true
  try {
    let disabled = 0
    let stopped = 0
    const failed: string[] = []
    const notStopped: string[] = []
    for (const row of rows.value) {
      try {
        await (row.kind === 'group' ? setChannelGroupStatus(row.id, false) : setTemplateStatus(row.id, false))
        disabled++
      } catch(e) {
        failed.push(row.name + ': ' + messageOf(e))
        continue
      }
      if (!cascade.value) continue
      try {
        stopped += ((await runDisableCascade(row.kind, row.id)).data as DisableDone | undefined)?.channels ?? 0
      } catch(e) {
        // 对象已停用、渠道没停：如实说出来，给得出重试的路
        notStopped.push(row.name + ': ' + messageOf(e))
      }
    }
    if (failed.length > 0) {
      ElMessage.warning(t('nasub.disable.partial', { ok: disabled, fail: failed.length }) + ' ' + failed.join('; '))
    } else if (notStopped.length > 0) {
      ElMessage.error({ message: t('nasub.disable.cascadeFail', { msg: notStopped.join('; ') }), duration: 8000, showClose: true })
    } else if (cascade.value) {
      ElMessage.success(t('nasub.disable.okCascade', { n: stopped }))
    } else {
      ElMessage.success(t('nasub.disable.ok'))
    }
    emit('done')
    visible.value = false
  } finally {
    running.value = false
  }
}
</script>

<style lang="scss" scoped>
.disable-lead {
  margin: 0 0 12px;
  color: var(--el-text-color-regular);
  line-height: 1.6;
}

.impact-error {
  margin: 8px 0 0;
  color: var(--el-color-danger);
  font-size: 12px;
  line-height: 1.5;
}

.disable-cascade {
  margin-top: 12px;
  height: auto;
  white-space: normal;
}
</style>
