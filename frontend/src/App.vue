<script setup lang="ts">
import { useRoute } from 'vue-router';
import AppShell from '@/components/AppShell.vue';
import ComposeModal from '@/components/ComposeModal.vue';
import PwaBanner from '@/components/PwaBanner.vue';
import ToastHost from '@/components/ToastHost.vue';

const route = useRoute();
</script>

<template>
  <RouterView v-if="route.meta.public" />
  <AppShell v-else>
    <RouterView />
  </AppShell>
  <ComposeModal />
  <PwaBanner />
  <ToastHost />
</template>
