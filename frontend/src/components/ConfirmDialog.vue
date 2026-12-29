<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue';
import { t } from '@/i18n';

const props = withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    body?: string;
    confirmLabel?: string;
    danger?: boolean;
    busy?: boolean;
  }>(),
  {
    body: '',
    confirmLabel: '',
    danger: false,
    busy: false,
  },
);

const emit = defineEmits<{
  cancel: [];
  confirm: [];
}>();

function onKeyDown(e: KeyboardEvent): void {
  if (props.open && e.key === 'Escape' && !props.busy) {
    e.preventDefault();
    emit('cancel');
  }
}

onMounted(() => window.addEventListener('keydown', onKeyDown));
onBeforeUnmount(() => window.removeEventListener('keydown', onKeyDown));
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="confirm-dialog-backdrop" @click.self="!busy && emit('cancel')">
      <div class="confirm-dialog" role="dialog" aria-modal="true" :aria-label="title">
        <h2 class="confirm-dialog__title">{{ title }}</h2>
        <p v-if="body" class="confirm-dialog__body">{{ body }}</p>
        <div class="confirm-dialog__actions">
          <button type="button" class="btn" :disabled="busy" @click="emit('cancel')">
            {{ t('cancel') }}
          </button>
          <button
            type="button"
            class="btn"
            :class="danger ? 'btn--danger-solid' : 'btn--primary'"
            :disabled="busy"
            @click="emit('confirm')"
          >
            {{ confirmLabel || t('confirm') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
