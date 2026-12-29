import { createRouter, createWebHashHistory } from 'vue-router';
import { dismissOwnedIme } from '@/ime';
import { useAuthStore } from '@/stores/auth';
import LoginView from '@/views/LoginView.vue';
import MailWorkspaceView from '@/views/MailWorkspaceView.vue';
import AccountsView from '@/views/AccountsView.vue';
import SettingsView from '@/views/SettingsView.vue';

export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', redirect: '/mail' },
    { path: '/login', name: 'login', component: LoginView, meta: { public: true } },
    { path: '/mail', name: 'mail', component: MailWorkspaceView },
    { path: '/accounts', name: 'accounts', component: AccountsView },
    { path: '/settings', name: 'settings', component: SettingsView },
    { path: '/:pathMatch(.*)*', redirect: '/mail' },
  ],
});

router.beforeEach(async (to) => {
  const auth = useAuthStore();
  await auth.bootstrap();

  const isPublic = Boolean(to.meta.public);
  if (!auth.isLoggedIn && !isPublic) {
    return { name: 'login', replace: true };
  }
  if (auth.isLoggedIn && to.name === 'login') {
    return { name: 'mail', replace: true };
  }
  return true;
});

router.afterEach(() => {
  dismissOwnedIme();
});
