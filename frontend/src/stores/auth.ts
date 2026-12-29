import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { fetchMe, logoutApi, type AuthUser } from '@/api/auth';
import { getStoredToken, onUnauthorized, setStoredToken } from '@/api/client';
import { connectWS, disconnectWS } from '@/api/ws';
import { closeUserMailDB, openUserMailDB } from '@/db';
import { t } from '@/i18n';
import { useAccountsStore } from './accounts';
import { useComposeStore } from './compose';
import { useMailStore } from './mail';
import { useUiStore } from './ui';

const USER_KEY = 'mgl.mail.user';

function readStoredUser(): AuthUser | null {
  try {
    const raw = localStorage.getItem(USER_KEY);
    return raw ? (JSON.parse(raw) as AuthUser) : null;
  } catch {
    return null;
  }
}

export const useAuthStore = defineStore('auth', () => {
  const token = ref<string | null>(getStoredToken());
  const user = ref<AuthUser | null>(readStoredUser());
  const bootstrapped = ref(false);

  const isLoggedIn = computed(() => Boolean(token.value && user.value));

  function setSession(nextToken: string, nextUser: AuthUser): void {
    token.value = nextToken;
    user.value = nextUser;
    setStoredToken(nextToken);
    try {
      localStorage.setItem(USER_KEY, JSON.stringify(nextUser));
    } catch {
      /* ignore */
    }
    openUserMailDB(nextUser.id);
    connectWS();
  }

  function clearLocalSession(): void {
    token.value = null;
    user.value = null;
    setStoredToken(null);
    try {
      localStorage.removeItem(USER_KEY);
    } catch {
      /* ignore */
    }
    try {
      useMailStore().reset();
    } catch {
      /* pinia may not be ready during early boot */
    }
    try {
      useComposeStore().reset();
    } catch {
      /* pinia may not be ready during early boot */
    }
    try {
      useAccountsStore().reset();
    } catch {
      /* pinia may not be ready during early boot */
    }
    disconnectWS();
    closeUserMailDB();
  }

  async function bootstrap(): Promise<void> {
    if (bootstrapped.value) return;
    bootstrapped.value = true;

    onUnauthorized(() => {
      const ui = useUiStore();
      clearLocalSession();
      ui.pushToast(t('sessionExpired'), 'error');
      if (location.hash !== '#/login') location.hash = '#/login';
    });

    if (token.value && user.value) {
      openUserMailDB(user.value.id);
      connectWS();
      // Silently refresh the session and profile in the background.
      try {
        const fresh = await fetchMe();
        user.value = fresh;
        localStorage.setItem(USER_KEY, JSON.stringify(fresh));
      } catch {
        /* 401 is handled by onUnauthorized; keep the cached session while offline so mail can still be read. */
      }
    }
  }

  async function logout(): Promise<void> {
    await logoutApi();
    clearLocalSession();
  }

  return {
    token,
    user,
    isLoggedIn,
    setSession,
    clearLocalSession,
    bootstrap,
    logout,
  };
});
