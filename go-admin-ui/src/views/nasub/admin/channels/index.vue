<template>
  <PageContainer>
    <ChannelsPanel admin />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import ChannelsPanel from '@/components/nasub/ChannelsPanel.vue'

// The backend entry of the shared channel panel (design doc §5.2): its name
// matches the seeded menu, so keep-alive holds it apart from the workspace
// entry, which renders the same panel without the admin columns.
defineOptions({ name: 'NaSubAdminChannels' })
</script>
