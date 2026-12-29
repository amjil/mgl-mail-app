import { defineStore } from 'pinia';
import { ref } from 'vue';
import { currentLocale, setLocale, type Locale } from '@/i18n';
import { cycleImeMode, getImeMode, onImeModeChange, setImeMode, type ImeMode } from '@/ime';

export type ThemeMode = 'auto' | 'light' | 'dark';

export interface ToastItem {
  id: number;
  message: string;
  kind: 'info' | 'error';
}

const THEME_KEY = 'mgl.mail.theme';
const FONT_KEY = 'mgl.mail.fontScale';
const darkMq = window.matchMedia('(prefers-color-scheme: dark)');

export const useUiStore = defineStore('ui', () => {
  const theme = ref<ThemeMode>(readTheme());
  const fontScale = ref<number>(readFontScale());
  const isDark = ref(false);
  const imeMode = ref<ImeMode>(getImeMode());
  const drawerOpen = ref(false);
  const toasts = ref<ToastItem[]>([]);
  let nextToastId = 1;

  function readTheme(): ThemeMode {
    try {
      const v = localStorage.getItem(THEME_KEY);
      if (v === 'auto' || v === 'light' || v === 'dark') return v;
    } catch {
      /* ignore */
    }
    return 'auto';
  }

  function readFontScale(): number {
    try {
      const n = Number(localStorage.getItem(FONT_KEY));
      if (Number.isFinite(n) && n >= 0.85 && n <= 1.35) return n;
    } catch {
      /* ignore */
    }
    return 1;
  }

  function applyTheme(mode: ThemeMode = theme.value): void {
    const dark = mode === 'dark' || (mode === 'auto' && darkMq.matches);
    isDark.value = dark;
    document.documentElement.dataset.theme = dark ? 'dark' : 'light';
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', dark ? '#0e1621' : '#edf4fb');
  }

  function setTheme(mode: ThemeMode): void {
    theme.value = mode;
    try {
      localStorage.setItem(THEME_KEY, mode);
    } catch {
      /* ignore */
    }
    applyTheme(mode);
  }

  function setFontScale(scale: number): void {
    const clamped = Math.min(1.35, Math.max(0.85, scale));
    fontScale.value = clamped;
    document.documentElement.style.setProperty('--app-font-scale', String(clamped));
    try {
      localStorage.setItem(FONT_KEY, String(clamped));
    } catch {
      /* ignore */
    }
  }

  function changeLocale(loc: Locale): void {
    setLocale(loc);
  }

  function updateImeMode(mode: ImeMode): void {
    setImeMode(mode);
  }

  function toggleIme(): void {
    cycleImeMode();
  }

  function pushToast(message: string, kind: 'info' | 'error' = 'info', ms = 3200): void {
    const id = nextToastId++;
    toasts.value.push({ id, message, kind });
    window.setTimeout(() => {
      toasts.value = toasts.value.filter((t) => t.id !== id);
    }, ms);
  }

  function init(): void {
    applyTheme(theme.value);
    document.documentElement.style.setProperty('--app-font-scale', String(fontScale.value));
    darkMq.addEventListener('change', () => {
      if (theme.value === 'auto') applyTheme('auto');
    });
    onImeModeChange((m) => {
      imeMode.value = m;
    });
  }

  return {
    theme,
    fontScale,
    isDark,
    locale: currentLocale,
    imeMode,
    drawerOpen,
    toasts,
    init,
    setTheme,
    setFontScale,
    changeLocale,
    updateImeMode,
    toggleIme,
    pushToast,
  };
});
