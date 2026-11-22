<template>
  <PageContainer>
    <ChannelsPanel />
  </PageContainer>
</template>

<script setup lang="ts">
import PageContainer from '@/components/PageContainer/index.vue'
import ChannelsPanel from '@/components/nasub/ChannelsPanel.vue'

// The workspace entry of the shared channel panel: no owner column, only the
// supplier's own active channels (the backend scope decides, the panel only
// hides what would not be filled). 上号 is open here too — the backend has
// always accepted supplier submissions; the panel gates the button on the
// nasub:channels:add permission (granted to the supplier role by migration).
defineOptions({ name: 'NaSubPortalChannels' })
</script>
