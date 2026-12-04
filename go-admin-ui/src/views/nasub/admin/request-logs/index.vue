<template>
  <PageContainer>
    <RequestLogsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import RequestLogsPanel from '@/components/nasub/RequestLogsPanel.vue'

// Request logs (backend entry of the supplier module): one row per uploaded
// batch with what its channels consumed in a time range, and the batch's
// consume logs in a dialog. Its name matches the seeded menu, so keep-alive
// holds it apart from the other entries.
defineOptions({ name: 'NaSubAdminRequestLogs' })
</script>
