<template>
  <!-- nasub proof 密码弹窗：五个页面共用的唯一实现（composables/useProof）。
       密码是弹窗本地态（打开即清空，不残留上一轮输入），确认时随事件上抛；
       只读 proof.visible/loading，不反向改 prop。 -->
  <el-dialog
    :model-value="proof.visible"
    :title="$t('nasub.proof.dialogTitle')"
    width="400px"
    append-to-body
    :close-on-click-modal="false"
    @update:model-value="(v: boolean) => { if (!v) emit('close') }"
  >
    <el-form @submit.prevent>
      <el-form-item :label="$t('nasub.proof.password')">
        <el-input
          v-model="password"
          type="password"
          show-password
          @keyup.enter="emit('confirm', password)"
        />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('close')">{{ $t('common.dialogCancel') }}</el-button>
      <el-button type="primary" :loading="proof.loading" @click="emit('confirm', password)">
        {{ $t('nasub.proof.confirm') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

import type { ProofState } from '@/composables/useProof'

const props = defineProps<{ proof: ProofState }>()
const emit = defineEmits<{ close: []; confirm: [password: string] }>()

// 密码留在弹窗本地：每次打开清空
const password = ref('')
watch(() => props.proof.visible, v => { if (v) password.value = '' })
</script>
