<template>
  <!--
    Carries the child routes of a user-created nested directory. A bare
    <router-view /> leaves the leaf pages outside keep-alive's reach: every
    visit rebuilds the page, losing its filters and scroll position.
  -->
  <!--
    The div is load-bearing: see RouterViewKeepAlive. Rendered as this
    component's own root, the router-view's content was left on screen when
    the container unmounted on the way out to a page outside it.
  -->
  <div>
    <router-view-keep-alive />
  </div>
</template>

<script setup lang="ts">
import RouterViewKeepAlive from '@/layout/components/RouterViewKeepAlive.vue'

// keep-alive matches `include` on the component name, and the list it is given
// holds route names from the backend menu
defineOptions({ name: 'ParentView' })
</script>
