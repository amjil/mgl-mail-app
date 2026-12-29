<script setup lang="ts">
import { currentLocale } from '@/i18n';

defineProps<{
  open: boolean;
  title: string;
  body: string;
  confirmLabel: string;
  danger?: boolean;
}>();

const emit = defineEmits<{
  cancel: [];
  confirm: [];
}>();

function cancelLabel(): string {
  return currentLocale.value === 'en' ? 'Cancel' : 'ᠪᠣᠯᠢᠬᠤ';
}
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="confirm-dialog-backdrop" @click.self="emit('cancel')">
      <div class="confirm-dialog" role="dialog" aria-modal="true">
        <h2 class="confirm-dialog__title">{{ title }}</h2>
        <p class="confirm-dialog__body">{{ body }}</p>
        <div class="confirm-dialog__actions">
          <button type="button" class="btn" @click="emit('cancel')">{{ cancelLabel() }}</button>
          <button
            type="button"
            class="btn"
            :class="danger ? 'btn--danger' : 'btn--primary'"
            @click="emit('confirm')"
          >
            {{ confirmLabel }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
