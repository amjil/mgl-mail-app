import { defineConfig } from 'vite';
import vue from '@vitejs/plugin-vue';
import { VitePWA } from 'vite-plugin-pwa';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const workspaceRoot = path.resolve(here, '..', '..');

export default defineConfig({
  plugins: [
    vue(),
    VitePWA({
      strategies: 'injectManifest',
      srcDir: 'src',
      filename: 'sw.ts',
      registerType: 'prompt',
      injectManifest: {
        globPatterns: ['**/*.{js,css,html,svg,png,ico,woff2,ttf}'],
        maximumFileSizeToCacheInBytes: 5 * 1024 * 1024,
      },
      includeAssets: [
        'icons/icon.svg',
        'apple-touch-icon-180x180.png',
        'pwa-192x192.png',
        'pwa-512x512.png',
        'maskable-icon-512x512.png',
      ],
      manifest: {
        id: '/',
        name: 'MGL Mail — ᠰᠢᠤᠳᠠᠨ',
        short_name: 'MGL Mail',
        description: 'ᠮᠣᠩᠭᠣᠯ ᠪᠢᠴᠢᠭ ᠦᠨ ᠢᠮᠡᠢᠯ ᠬᠡᠷᠡᠭᠯᠡᠭᠡ',
        lang: 'mn-Mong',
        start_url: '/',
        scope: '/',
        display: 'standalone',
        orientation: 'any',
        launch_handler: {
          client_mode: ['focus-existing', 'auto'],
        },
        theme_color: '#edf4fb',
        background_color: '#edf4fb',
        icons: [
          { src: '/pwa-192x192.png', sizes: '192x192', type: 'image/png' },
          { src: '/pwa-512x512.png', sizes: '512x512', type: 'image/png' },
          {
            src: '/maskable-icon-512x512.png',
            sizes: '512x512',
            type: 'image/png',
            purpose: 'maskable',
          },
        ],
      },
      devOptions: {
        enabled: false,
      },
    }),
  ],
  resolve: {
    alias: {
      '@': path.resolve(here, 'src'),
    },
  },
  server: {
    host: true,
    port: 5180,
    fs: {
      allow: [here, workspaceRoot],
    },
  },
  preview: {
    host: true,
    port: 5180,
  },
  optimizeDeps: {
    exclude: ['mgl-common-ui', 'mgl-web-ime', 'mongolian-editor'],
  },
  build: {
    target: 'es2020',
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('dexie')) return 'vendor-db';
          if (id.includes('dompurify')) return 'vendor-sanitize';
          if (id.includes('mgl-web-ime')) return 'vendor-ime';
          if (id.includes('mongolian-editor') || id.includes('mgl-common-ui')) return 'vendor-ui';
        },
      },
    },
  },
});
