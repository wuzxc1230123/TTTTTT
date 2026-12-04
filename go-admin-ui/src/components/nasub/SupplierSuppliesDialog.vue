<template>
  <el-dialog
    v-model="visible"
    :title="supplier ? `${$t('nasub.users.channelManage')} · ${supplier.username}` : $t('nasub.users.channelManage')"
    width="85%"
    top="5vh"
    destroy-on-close
    class="supplier-supplies-dialog"
  >
    <!-- 与渠道管理页（/nasub/admin/channels）同一个主表面板：同一套筛选/
         列/批次启停/测试/修改，点渠道名称进子表明细。数据按该供应商
         user_id 收窄（总代由后端按家族展开，与供应商行的家族合计同口径）。 -->
    <SuppliesPanel v-if="supplier" :user-id="supplier.userId" />
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

import SuppliesPanel from '@/components/nasub/SuppliesPanel.vue'
import type { SupplierView } from '@/api/nasub'

/**
 * 供应商管理页「渠道管理」弹窗：不再自持一份主表实现，直接复用渠道管理
 * 页的 SuppliesPanel（传 userId 只看该供应商名下批次），保证两侧逻辑
 * 永远一致；destroy-on-close 让每次打开都按当前供应商重挂载重查。
 */
const props = defineProps<{ visible: boolean; supplier: SupplierView | null }>()
const emit = defineEmits<{ 'update:visible': [value: boolean] }>()

const visible = ref(props.visible)
watch(() => props.visible, v => { visible.value = v })
watch(visible, v => {
  emit('update:visible', v)
})
</script>
