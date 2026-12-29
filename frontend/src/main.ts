import 'mgl-common-ui/style.css';
import '@/styles/tokens.css';
import '@/styles/layout.css';
import '@/styles/accounts.css';
import '@/styles/mail.css';
import '@/styles/compose.css';

import { createApp } from 'vue';
import { createPinia } from 'pinia';
import { initVisualViewport, install } from 'mgl-common-ui';
import { applyLocaleToDocument } from '@/i18n';
import { trackImeKeyboard } from '@/ime';
import { initPwa } from '@/pwa';
import { router } from '@/router';
import { useUiStore } from '@/stores/ui';
import App from './App.vue';

initVisualViewport();
trackImeKeyboard();
applyLocaleToDocument();
initPwa();
install({ selector: '.mn-surface', keyboard: false, drag: false, historySwipe: false });

const app = createApp(App);
const pinia = createPinia();
app.use(pinia);
useUiStore(pinia).init();
app.use(router);
app.mount('#app');
