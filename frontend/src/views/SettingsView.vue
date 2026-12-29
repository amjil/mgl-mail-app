<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { apiBase, setApiBase } from '@/api/client';
import { clearMailCache } from '@/db';
import { t, type Locale } from '@/i18n';
import type { ImeMode } from '@/ime';
import { useUiStore, type ThemeMode } from '@/stores/ui';

const ui = useUiStore();
const serverUrl = ref(apiBase());
const storageUsageText = ref('—');

const locales: { value: Locale; label: string }[] = [
  { value: 'mn', label: 'ᠮᠣᠩᠭᠣᠯ' },
  { value: 'en', label: 'English' },
];

const themes: ThemeMode[] = ['auto', 'light', 'dark'];
const imeModes: ImeMode[] = ['mongol', 'latin', 'system'];
const fontScales = [0.9, 1, 1.1, 1.25];

function saveServer(): void {
  setApiBase(serverUrl.value);
  ui.pushToast(t('saved'));
}

async function refreshStorage(): Promise<void> {
  try {
    if (!navigator.storage?.estimate) return;
    const { usage = 0, quota = 0 } = await navigator.storage.estimate();
    const mb = (n: number) => `${(n / (1024 * 1024)).toFixed(1)} MB`;
    storageUsageText.value = quota > 0 ? `${mb(usage)} / ${mb(quota)}` : mb(usage);
  } catch {
    storageUsageText.value = '—';
  }
}

async function handleClearCache(): Promise<void> {
  await clearMailCache();
  await refreshStorage();
  ui.pushToast(t('cacheCleared'));
}

onMounted(() => {
  void refreshStorage();
});
</script>

<template>
  <section class="mail-view">
    <header class="mail-view__head">
      <button type="button" class="app-menu-btn" :title="t('menu')" @click="ui.drawerOpen = true">☰</button>
      <h1 class="mail-view__title">{{ t('settings') }}</h1>
    </header>

    <div class="mail-view__body mn-surface">
      <div class="settings-cols">
        <div class="settings-card">
          <span class="settings-label">{{ t('language') }}</span>
          <div class="settings-chips">
            <button
              v-for="item in locales"
              :key="item.value"
              type="button"
              class="chip"
              :class="{ 'is-active': ui.locale === item.value }"
              @click="ui.changeLocale(item.value)"
            >
              {{ item.label }}
            </button>
          </div>
        </div>

        <div class="settings-card">
          <span class="settings-label">{{ t('theme') }}</span>
          <div class="settings-chips">
            <button
              v-for="m in themes"
              :key="m"
              type="button"
              class="chip"
              :class="{ 'is-active': ui.theme === m }"
              @click="ui.setTheme(m)"
            >
              {{ m === 'auto' ? t('themeAuto') : m === 'light' ? t('themeLight') : t('themeDark') }}
            </button>
          </div>
        </div>

        <div class="settings-card">
          <span class="settings-label">{{ t('imeMode') }}</span>
          <div class="settings-chips">
            <button
              v-for="m in imeModes"
              :key="m"
              type="button"
              class="chip"
              :class="{ 'is-active': ui.imeMode === m }"
              @click="ui.updateImeMode(m)"
            >
              {{ m === 'mongol' ? t('imeMongol') : m === 'latin' ? t('imeLatin') : t('imeSystem') }}
            </button>
          </div>
        </div>

        <div class="settings-card">
          <span class="settings-label">{{ t('fontSize') }}</span>
          <div class="settings-chips">
            <button
              v-for="s in fontScales"
              :key="s"
              type="button"
              class="chip"
              :class="{ 'is-active': Math.abs(ui.fontScale - s) < 0.01 }"
              @click="ui.setFontScale(s)"
            >
              {{ Math.round(s * 100) }}%
            </button>
          </div>
        </div>

        <div class="settings-card">
          <span class="settings-label">{{ t('server') }}</span>
          <input v-model="serverUrl" type="url" class="mn-input mn-input-latin settings-input" spellcheck="false" />
          <button type="button" class="btn btn--primary" @click="saveServer">{{ t('save') }}</button>
        </div>

        <div class="settings-card">
          <span class="settings-label">{{ t('localCache') }}</span>
          <span class="auth-hint">{{ storageUsageText }}</span>
          <button type="button" class="btn btn--danger" @click="handleClearCache">{{ t('clearCache') }}</button>
        </div>
      </div>
    </div>
  </section>
</template>
