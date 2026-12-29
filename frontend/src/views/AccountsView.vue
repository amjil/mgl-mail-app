<script setup lang="ts">
import { t } from '@/i18n';
import { useUiStore } from '@/stores/ui';

const ui = useUiStore();
</script>

<template>
  <section class="mail-view">
    <header class="mail-view__head">
      <button type="button" class="app-menu-btn" :title="t('menu')" @click="ui.drawerOpen = true">☰</button>
      <h1 class="mail-view__title">{{ t('accounts') }}</h1>
    </header>

    <div class="mail-view__body mn-surface">
      <div class="empty-card">
        <p>{{ t('accountsPhaseHint') }}</p>
      </div>
    </div>
  </section>
</template>
