<script setup lang="ts">
import { useUiStore } from '@/stores/ui';
const ui = useUiStore();
</script>

<template>
  <Teleport to="body">
    <div v-if="ui.toasts.length" class="app-toasts" role="status" aria-live="polite">
      <div
        v-for="item in ui.toasts"
        :key="item.id"
        class="app-toast"
        :class="{ 'app-toast--error': item.kind === 'error' }"
      >
        {{ item.message }}
      </div>
    </div>
  </Teleport>
</template>
