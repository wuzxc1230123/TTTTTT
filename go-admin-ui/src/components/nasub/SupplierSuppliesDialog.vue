<template>
  <el-dialog
    v-model="visible"
    :title="supplier ? `${$t('nasub.users.channelManage')} · ${supplier.username}` : $t('nasub.users.channelManage')"
    width="1120px"
    top="6vh"
    append-to-body
    destroy-on-close
    class="ga-dlg ga-dlg--md supplier-supplies-dialog"
  >
    <!-- 与渠道管理页（/nasub/admin/channels）同一个主表面板：同一套筛选
         与列，只显示批次名称；readonly = 纯读——无测试/修改按钮、批次状态
         退为标签、明细弹窗同样只读。数据按该供应商 user_id 收窄（总代由
         后端按家族展开，与供应商行的家族合计同口径）。 -->
    <SuppliesPanel v-if="supplier" :user-id="supplier.userId" readonly />
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'
import type { SupplierView } from '@/api/nasub'

/**
 * 「渠道管理」弹窗（供应商管理页 / 工作台子供应商管理页共用）：不再自持
 * 一份主表实现，直接复用渠道管理页的 SuppliesPanel（传 userId 只看该
 * 供应商名下批次，readonly 纯读——无测试/修改/启停，明细弹窗同样只读），
 * 保证各入口逻辑永远一致；destroy-on-close 让每次打开都按当前供应商
 * 重挂载重查。
 */
const props = defineProps<{ visible: boolean; supplier: SupplierView | null }>()
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
})
</script>
