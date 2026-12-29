import { ref } from 'vue';
import { registerSW } from 'virtual:pwa-register';

interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>;
}

const UPDATE_CHECK_MS = 60 * 60 * 1000;

export const pwaCanInstall = ref(false);
export const pwaNeedRefresh = ref(false);
export const pwaOffline = ref(typeof navigator !== 'undefined' ? !navigator.onLine : false);

let deferredPrompt: BeforeInstallPromptEvent | null = null;
let updateSW: ((reloadPage?: boolean) => Promise<void>) | null = null;

export function isStandalone(): boolean {
  return (
    window.matchMedia?.('(display-mode: standalone)').matches === true ||
    (window.navigator as Navigator & { standalone?: boolean }).standalone === true
  );
}

export async function promptInstallApp(): Promise<boolean> {
  if (!deferredPrompt) return false;
  const p = deferredPrompt;
  deferredPrompt = null;
  pwaCanInstall.value = false;
  await p.prompt();
  const { outcome } = await p.userChoice;
  return outcome === 'accepted';
}

export async function applyPwaUpdate(): Promise<void> {
  if (!updateSW) return;
  pwaNeedRefresh.value = false;
  await updateSW(true);
}

export function dismissPwaUpdate(): void {
  pwaNeedRefresh.value = false;
}

export function initPwa(): void {
  window.addEventListener('beforeinstallprompt', (e) => {
    e.preventDefault();
    deferredPrompt = e as BeforeInstallPromptEvent;
    pwaCanInstall.value = !isStandalone();
  });

  window.addEventListener('appinstalled', () => {
    deferredPrompt = null;
    pwaCanInstall.value = false;
  });

  window.addEventListener('online', () => { pwaOffline.value = false; });
  window.addEventListener('offline', () => { pwaOffline.value = true; });

  if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return;

  updateSW = registerSW({
    immediate: true,
    onNeedRefresh() {
      pwaNeedRefresh.value = true;
    },
    onRegisteredSW(_swUrl, reg) {
      if (!reg) return;
      window.setInterval(() => {
        if (document.visibilityState === 'visible' && navigator.onLine) {
          void reg.update();
        }
      }, UPDATE_CHECK_MS);
    },
  });
}
