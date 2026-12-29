<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { wsStatus } from '@/api/ws';
import { t } from '@/i18n';
import { promptInstallApp, pwaCanInstall } from '@/pwa';
import { useAuthStore } from '@/stores/auth';
import { useUiStore } from '@/stores/ui';

const route = useRoute();
const router = useRouter();
const auth = useAuthStore();
const ui = useUiStore();

const menuOpen = ref(false);
const avatarWrapRef = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});

const isMongolian = (s: string) => /[\u1800-\u18AF]/.test(s);

const displayName = computed(() => {
  const u = auth.user;
  return u?.display_name || u?.username || u?.email?.split('@')[0] || 'Mail';
});

const subLabel = computed(() => {
  const u = auth.user;
  if (!u) return '';
  if (u.username && u.username !== displayName.value) return `@${u.username}`;
  if (u.email && u.email !== displayName.value) return u.email;
  return '';
});

const avatarInitial = computed(() => {
  const chars = Array.from(displayName.value.trim());
  const first = chars[0] || 'M';
  const cp = first.codePointAt(0) ?? 0;
  if (cp >= 0x1800 && cp <= 0x18af) {
    const next = chars[1]?.codePointAt(0) ?? 0;
    return (next >= 0x180b && next <= 0x180d) || next === 0x180f ? first + chars[1] : first;
  }
  return first.toUpperCase();
});

const connLabel = computed(() => {
  if (wsStatus.value === 'connected') return t('wsConnected');
  if (wsStatus.value === 'connecting') return t('wsConnecting');
  return t('wsOffline');
});

const imeLabel = computed(() => {
  if (ui.imeMode === 'mongol') return t('imeMongol');
  if (ui.imeMode === 'latin') return t('imeLatin');
  return t('imeSystem');
});

const navItems = computed(() => [
  { name: 'mail', to: '/mail', label: t('inbox') },
  { name: 'accounts', to: '/accounts', label: t('accounts') },
  { name: 'settings', to: '/settings', label: t('settings') },
]);

function positionMenu(): void {
  const rect = avatarWrapRef.value?.getBoundingClientRect();
  if (!rect) return;
  const vh = window.visualViewport?.height ?? window.innerHeight;
  const vw = window.visualViewport?.width ?? window.innerWidth;
  const left = Math.max(8, Math.round(rect.right + 10));
  const bottom = Math.max(10, Math.round(vh - rect.bottom));
  menuStyle.value = {
    left: `${left}px`,
    bottom: `${bottom}px`,
    maxWidth: `${Math.max(150, Math.round(vw - left - 12))}px`,
  };
}

function toggleMenu(): void {
  menuOpen.value = !menuOpen.value;
  if (menuOpen.value) positionMenu();
}

function closeMenu(): void {
  menuOpen.value = false;
}

function cycleTheme(): void {
  const next = ui.theme === 'auto' ? 'light' : ui.theme === 'light' ? 'dark' : 'auto';
  ui.setTheme(next);
}

async function handleInstallPwa(): Promise<void> {
  closeMenu();
  const ok = await promptInstallApp();
  if (ok) ui.pushToast(t('installDone'));
}

async function handleLogout(): Promise<void> {
  closeMenu();
  ui.drawerOpen = false;
  await auth.logout();
  await router.replace({ name: 'login' });
}

function onDocPointerDown(e: PointerEvent): void {
  if (!menuOpen.value) return;
  const target = e.target as Node | null;
  if (avatarWrapRef.value?.contains(target)) return;
  const menuEl = document.getElementById('mgl-mail-profile-menu');
  if (menuEl?.contains(target)) return;
  closeMenu();
}

function onKeyDown(e: KeyboardEvent): void {
  if (e.key !== 'Escape') return;
  if (menuOpen.value) closeMenu();
  else if (ui.drawerOpen) ui.drawerOpen = false;
}

onMounted(() => {
  document.addEventListener('pointerdown', onDocPointerDown, true);
  window.addEventListener('keydown', onKeyDown);
  window.addEventListener('resize', positionMenu);
});

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocPointerDown, true);
  window.removeEventListener('keydown', onKeyDown);
  window.removeEventListener('resize', positionMenu);
});
</script>

<template>
  <div class="app-shell mn-shell" :class="{ 'is-drawer-open': ui.drawerOpen }">
    <aside class="app-rail mn-rail">
      <RouterLink to="/mail" class="app-rail__brand" @click="ui.drawerOpen = false">
        {{ t('appName') }}
      </RouterLink>
      <div class="app-rail__rule" />
      <nav class="app-rail__links">
        <RouterLink
          v-for="item in navItems"
          :key="item.name"
          :to="item.to"
          class="app-rail__link"
          :class="{ 'is-active': route.name === item.name }"
          @click="ui.drawerOpen = false"
        >
          <span class="app-rail__label">{{ item.label }}</span>
        </RouterLink>
      </nav>
      <div class="app-rail__foot">
        <div ref="avatarWrapRef" class="app-avatar-wrap">
          <button
            type="button"
            class="app-avatar-btn"
            :class="{ 'is-active': menuOpen }"
            :title="`${displayName} · ${connLabel}`"
            @click="toggleMenu"
          >
            <img v-if="auth.user?.avatar_url" :src="auth.user.avatar_url" alt="" class="app-avatar-img" />
            <span v-else :class="{ 'app-avatar-mn': isMongolian(avatarInitial) }">{{ avatarInitial }}</span>
          </button>
          <span class="app-avatar-status" :data-status="wsStatus" aria-hidden="true" />
        </div>
      </div>
    </aside>

    <div class="app-drawer-backdrop" @click="ui.drawerOpen = false" />

    <main class="app-main">
      <slot />
    </main>

    <Teleport to="body">
      <div
        v-if="menuOpen"
        id="mgl-mail-profile-menu"
        class="app-profile-menu"
        :style="menuStyle"
        role="menu"
      >
        <div class="app-profile-menu__head">
          <span class="app-profile-menu__name" :class="{ 'is-sideways': !isMongolian(displayName) }">
            {{ displayName }}
          </span>
          <span v-if="subLabel" class="app-profile-menu__sub">{{ subLabel }}</span>
          <span class="app-profile-menu__conn">
            <span class="app-profile-menu__conn-dot" :data-status="wsStatus" />
            <span>{{ connLabel }}</span>
          </span>
        </div>

        <div class="app-profile-menu__items">
          <button type="button" class="app-profile-menu__item" @click="ui.toggleIme()">
            <span class="app-profile-menu__glyph">{{ ui.imeMode === 'mongol' ? 'ᠮ' : ui.imeMode === 'latin' ? 'A' : '⌨' }}</span>
            <span class="app-profile-menu__label" :class="{ 'is-sideways': !isMongolian(imeLabel) }">
              {{ imeLabel }}
            </span>
          </button>

          <button type="button" class="app-profile-menu__item" @click="cycleTheme">
            <span class="app-profile-menu__glyph">{{ ui.theme === 'dark' ? '☾' : ui.theme === 'light' ? '☀' : '◐' }}</span>
            <span class="app-profile-menu__label">{{ t('theme') }}</span>
          </button>

          <button v-if="pwaCanInstall" type="button" class="app-profile-menu__item" @click="handleInstallPwa">
            <span class="app-profile-menu__glyph">⬇</span>
            <span class="app-profile-menu__label">{{ t('installApp') }}</span>
          </button>

          <button type="button" class="app-profile-menu__item is-danger" @click="handleLogout">
            <span class="app-profile-menu__glyph">↪</span>
            <span class="app-profile-menu__label">{{ t('logout') }}</span>
          </button>
        </div>
      </div>
    </Teleport>
  </div>
</template>
