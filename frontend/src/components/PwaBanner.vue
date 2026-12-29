<script setup lang="ts">
import { t } from '@/i18n';
import { applyPwaUpdate, dismissPwaUpdate, pwaNeedRefresh, pwaOffline } from '@/pwa';
</script>

<template>
  <Teleport to="body">
    <div v-if="pwaOffline" class="pwa-banner is-offline" role="status">
      <span>{{ t('pwaOfflineBanner') }}</span>
    </div>

    <div v-else-if="pwaNeedRefresh" class="pwa-banner" role="status">
      <span>{{ t('pwaUpdateReady') }}</span>
      <div class="pwa-banner__actions">
        <button type="button" class="pwa-banner__btn is-primary" @click="applyPwaUpdate">
          {{ t('reloadNow') }}
        </button>
        <button type="button" class="pwa-banner__btn" @click="dismissPwaUpdate">×</button>
      </div>
    </div>
  </Teleport>
</template>
