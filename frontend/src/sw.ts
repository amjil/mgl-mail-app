import { clientsClaim } from 'workbox-core';
import {
  cleanupOutdatedCaches,
  createHandlerBoundToURL,
  precacheAndRoute,
} from 'workbox-precaching';
import { NavigationRoute, registerRoute } from 'workbox-routing';
import { CacheFirst, NetworkOnly } from 'workbox-strategies';
import { CacheableResponsePlugin } from 'workbox-cacheable-response';
import { ExpirationPlugin } from 'workbox-expiration';

interface SwGlobal {
  __WB_MANIFEST: Array<{ url: string; revision: string | null }>;
  location: Location;
  skipWaiting(): Promise<void>;
  addEventListener(type: 'message', listener: (ev: { data?: { type?: string } }) => void): void;
}

const sw = self as unknown as SwGlobal;

cleanupOutdatedCaches();
// Keep the literal injectManifest token after type-only casts are stripped.
precacheAndRoute((self as unknown as SwGlobal).__WB_MANIFEST);
clientsClaim();

const isSameOrigin = (url: URL) => url.origin === sw.location.origin;

// Fall back only for frontend hash-route navigations; leave API and WS paths alone.
registerRoute(
  new NavigationRoute(createHandlerBoundToURL('/index.html'), {
    denylist: [/^\/api\//, /^\/ws$/, /^\/health$/, /^\/ready$/],
  }),
);

// Never cache mail APIs, attachment streams, or WebSocket requests.
registerRoute(
  ({ url }) =>
    isSameOrigin(url) &&
    (url.pathname.startsWith('/api/') || url.pathname === '/ws'),
  new NetworkOnly(),
);

// Keep Traditional Mongolian fonts available offline.
registerRoute(
  ({ url }) => isSameOrigin(url) && /\.(?:woff2?|ttf|otf)$/i.test(url.pathname),
  new CacheFirst({
    cacheName: 'mgl-mail-fonts',
    plugins: [
      new CacheableResponsePlugin({ statuses: [0, 200] }),
      new ExpirationPlugin({ maxEntries: 16, maxAgeSeconds: 365 * 24 * 60 * 60 }),
    ],
  }),
);

sw.addEventListener('message', (event) => {
  if (event.data?.type === 'SKIP_WAITING') {
    void sw.skipWaiting();
  }
});
