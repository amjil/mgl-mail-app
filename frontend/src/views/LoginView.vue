<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { apiBase, setApiBase } from '@/api/client';
import { fetchOidcConfig, finishOidcLogin, OidcError, startOidcLogin } from '@/api/auth';
import { t, type MessageKey } from '@/i18n';
import { useAuthStore } from '@/stores/auth';

const route = useRoute();
const router = useRouter();
const auth = useAuthStore();

const serverUrl = ref(apiBase());
const busy = ref(false);
const hintKey = ref<MessageKey>('oidcHint');
const errorText = ref('');

const ERROR_MAP: Record<string, MessageKey> = {
  access_denied: 'oidcErrCancelled',
  expired: 'oidcErrExpired',
  invalid_state: 'oidcErrInvalidState',
  provider_unavailable: 'oidcErrUnavailable',
};

function mapError(err: unknown): string {
  if (err instanceof OidcError) {
    return t(ERROR_MAP[err.code] ?? 'oidcErrGeneric');
  }
  return err instanceof Error ? err.message : t('oidcErrGeneric');
}

async function handleSubmit(): Promise<void> {
  errorText.value = '';
  setApiBase(serverUrl.value);
  busy.value = true;
  try {
    const url = await startOidcLogin();
    location.assign(url);
  } catch (err) {
    errorText.value = mapError(err);
    busy.value = false;
  }
}

onMounted(async () => {
  const state = typeof route.query.state === 'string' ? route.query.state : '';
  const status = typeof route.query.status === 'string' ? route.query.status : '';
  const result = typeof route.query.result === 'string' ? route.query.result : '';

  if (state) {
    busy.value = true;
    hintKey.value = 'oidcSigningIn';
    try {
      const session = await finishOidcLogin({ state, status, result });
      auth.setSession(session.token, session.user);
      await router.replace({ name: 'mail' });
    } catch (err) {
      hintKey.value = 'oidcHint';
      errorText.value = mapError(err);
      busy.value = false;
      await router.replace({ name: 'login' });
    }
    return;
  }

  try {
    const enabled = await fetchOidcConfig();
    if (!enabled) {
      errorText.value = t('oidcDisabled');
      busy.value = true;
    }
  } catch {
    /* Keep the button clickable if the backend is unreachable so the server URL can still be edited. */
  }
});
</script>

<template>
  <div class="auth-page">
    <section class="auth-card">
      <div class="auth-brand">
        <span class="auth-title">{{ t('appName') }}</span>
        <span class="auth-subtitle">{{ t('login') }}</span>
      </div>

      <form class="auth-form" @submit.prevent="handleSubmit">
        <label class="auth-field">
          <span class="auth-label">{{ t('server') }}</span>
          <input
            v-model="serverUrl"
            type="url"
            class="mn-input mn-input-latin auth-input"
            autocomplete="off"
            spellcheck="false"
            @input="errorText = ''; busy = false"
          />
        </label>

        <p class="auth-hint">{{ t(hintKey) }}</p>
        <p v-if="errorText" class="auth-error" role="alert">{{ errorText }}</p>

        <button type="submit" class="btn btn--primary" :disabled="busy">
          {{ t('loginWithMglId') }}
        </button>
      </form>
    </section>
  </div>
</template>
