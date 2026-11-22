<template>
  <el-form ref="form" :model="userForm" :rules="rules" label-width="auto">
    <el-form-item :label="$t('profile.info.nickName')" prop="nickName">
      <el-input v-model="userForm.nickName" />
    </el-form-item>
    <el-form-item>
      <el-button type="primary" size="mini" @click="submit">{{ $t('profile.save') }}</el-button>
      <el-button type="danger" size="mini" @click="close">{{ $t('profile.close') }}</el-button>
    </el-form-item>
  </el-form>
</template>

<script>
import { useTagsViewStore } from '@/stores/tagsView'
import { updateUser } from '@/api/admin/sys-user'

export default {
  props: {
    // eslint-disable-next-line vue/require-default-prop
    user: { type: Object }
  },
  data() {
    return {
      userForm: { ...this.user }
    }
  },
  computed: {
    /**
     * Rebuilt per render rather than held in data(), which runs once: a message
     * built from t() there keeps whichever language the page was opened in,
     * including one already displayed under a field.
     */
    rules() {
      return {
        nickName: [
          { required: true, message: this.$t('profile.info.rules.nickName'), trigger: 'blur' }
        ]
      }
    }
  },
  methods: {
    submit() {
      this.$refs['form'].validate(valid => {
        if (valid) {
          updateUser(this.userForm).then(response => {
            if (response.code === 200) {
              this.msgSuccess(response.msg)
            } else {
              this.msgError(response.msg)
            }
          })
        }
      })
    },
    close() {
      useTagsViewStore().delView(this.$route)
      this.$router.push({ path: '/index' })
    }
  }
}
</script>
