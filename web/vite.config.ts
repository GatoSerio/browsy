import { readFileSync } from 'node:fs'
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { VitePWA } from 'vite-plugin-pwa'
import pkg from './package.json'
import lock from './package-lock.json'

// The web app's libraries and their exact versions, for the About page.
const packages = lock.packages as Record<string, { version?: string }>
const webDeps = Object.keys(pkg.dependencies).map((name) => ({ name, version: packages[`node_modules/${name}`]?.version ?? '' }))

// Only the versions go in the main bundle; the notes load with What's new.
const versions = [...readFileSync(new URL('../CHANGELOG.md', import.meta.url), 'utf8').matchAll(/^## \[([^\]]+)\]/gm)].map((m) => m[1])

// main.tsx reads the language before it starts the app (start.tsx): the page
// asks for both at once, so the app doesn't wait for a second trip.
const appAtOnce: Plugin = {
  name: 'app-at-once',
  transformIndexHtml: {
    order: 'post',
    handler: (_, { bundle }) =>
      Object.values(bundle ?? {})
        .filter((c) => c.type === 'chunk' && c.facadeModuleId?.endsWith('/src/start.tsx'))
        .map((c) => ({ tag: 'link', attrs: { rel: 'modulepreload', crossorigin: true, href: `/${c.fileName}` }, injectTo: 'head' })),
  },
}

export default defineConfig({
  define: { __WEB_DEPS__: JSON.stringify(webDeps), __VERSIONS__: JSON.stringify(versions) },
  plugins: [
    react(),
    tailwindcss(),
    appAtOnce,
    VitePWA({
      registerType: 'autoUpdate',
      includeAssets: ['icon.svg'],
      manifest: {
        name: 'Browsy',
        short_name: 'Browsy',
        description: 'Your home server’s disks in your browser',
        theme_color: '#0f172a',
        background_color: '#0f172a',
        display: 'standalone',
        start_url: '/',
        icons: [
          // Full-bleed squares with the folder inside the maskable safe zone, so
          // launchers that crop to a circle or squircle never cut it.
          { src: 'icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
          { src: 'icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
          { src: 'icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'maskable' },
          { src: 'icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
        ],
        // Android (and desktop Chrome) list Browsy in other apps' Share menu.
        // public/share-target.js receives the share in the service worker.
        share_target: {
          action: '/share-target',
          method: 'POST',
          enctype: 'multipart/form-data',
          params: { title: 'title', text: 'text', url: 'url', files: [{ name: 'files', accept: ['*/*', 'image/*', 'video/*', 'audio/*', 'text/*', 'application/*'] }] },
        },
      },
      workbox: {
        importScripts: ['/share-target.js', '/kept-covers.js', '/push.js'],
        globPatterns: ['**/*.{js,css,html,woff2}'],
        // Only app pages fall back to the cached app. API calls, file
        // downloads, WebDAV, calendar links and the Nextcloud endpoints (whose
        // login page the sync apps open in this browser) always go to the server.
        navigateFallbackDenylist: [/^\/(api|dav|cal|caldav|carddav|\.well-known|remote\.php|ocs|status\.php|index\.php|login|public\.php|m|kobo|kobosync|rest|jellyfin|web|mcp)(\/|$)/],
        // The formatter (Prettier, a few MB) is fetched when someone presses
        // Format, and the 3D viewer when a model is opened: not kept offline
        // for everyone.
        // Optional parts (src/modules) are for the installs that turn them on.
        // The PDF tools' library (pdf-lib) too, fetched when they're first used.
        // And the languages: each device fetches its own.
        globIgnores: ['**/prettier-*.js', '**/three-*.js', '**/pdflib-*.js', '**/module-*.js', '**/language-*.js'],
        // Those of the last two are kept once used, for when there is no
        // connection. Their names change with what is in them.
        runtimeCaching: [{ urlPattern: /\/assets\/(module|language)-[^/]*\.js$/, handler: 'CacheFirst', options: { cacheName: 'browsy-assets', expiration: { maxEntries: 60 } } }],
      },
    }),
  ],
  build: {
    rolldownOptions: {
      output: {
        // Prettier's pieces are named apart, so the offline cache can leave them out.
        // So are three.js's, for 3D models.
        chunkFileNames: (chunk) =>
          chunk.moduleIds.some((id) => id.includes('/node_modules/prettier/'))
            ? 'assets/prettier-[name]-[hash].js'
            : chunk.moduleIds.some((id) => id.includes('/node_modules/three/'))
              ? 'assets/three-[name]-[hash].js'
              : chunk.moduleIds.some((id) => id.includes('/node_modules/pdf-lib/'))
                ? 'assets/pdflib-[name]-[hash].js'
                : chunk.moduleIds.some((id) => id.includes('/src/languages/'))
                ? 'assets/language-[name]-[hash].js'
                : /\/src\/modules\/[^/]+\//.test(chunk.facadeModuleId ?? '')
                  ? 'assets/module-[name]-[hash].js'
                  : 'assets/[name]-[hash].js',
      },
    },
  },
  server: {
    fs: { allow: ['..'] }, // CHANGELOG.md, at the top of the repository
    proxy: { '/api': 'http://localhost:8080' },
  },
})
