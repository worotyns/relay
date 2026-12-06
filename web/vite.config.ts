/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { VitePWA } from 'vite-plugin-pwa'
import { fileURLToPath, URL } from 'node:url'
import { readFileSync } from 'node:fs'

/**
 * Dev proxy target. Priority: VITE_API_TARGET, PORT, then the port in the
 * repository config.yaml, then 8080. This keeps `task dev` working when the
 * backend is moved to another port.
 */
function devApiTarget(): string {
  if (process.env.VITE_API_TARGET) return process.env.VITE_API_TARGET
  let port = process.env.PORT
  if (!port) {
    try {
      const config = readFileSync(new URL('../config.yaml', import.meta.url), 'utf8')
      port = /^\s*port:\s*(\d+)/m.exec(config)?.[1]
    } catch {
      // config.yaml is optional
    }
  }
  return `http://localhost:${port || '8080'}`
}

const apiTarget = devApiTarget()

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    VitePWA({
      registerType: 'autoUpdate',
      injectRegister: false,
      includeAssets: ['icons/icon-192.png', 'icons/icon-512.png', 'icons/icon-maskable-512.png'],
      manifest: {
        name: 'relay.',
        short_name: 'relay.',
        description: 'One stream. Many Spaces. Humans and agents.',
        start_url: '/',
        scope: '/',
        display: 'standalone',
        background_color: '#282A36',
        theme_color: '#282A36',
        orientation: 'portrait-primary',
        icons: [
          { src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png' },
          { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png' },
          { src: '/icons/icon-maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
        ],
      },
      workbox: {
        globPatterns: ['**/*.{js,css,html,svg,png,woff,woff2}'],
        navigateFallback: '/index.html',
        navigateFallbackDenylist: [/^\/api\//, /^\/mcp/, /^\/healthz/, /^\/readyz/],
        cleanupOutdatedCaches: true,
        clientsClaim: true,
        skipWaiting: true,
        runtimeCaching: [
          {
            // Authenticated post images only. Everything else under /api is network-only.
            urlPattern: ({ url, request }) =>
              request.destination === 'image' && url.pathname.startsWith('/api/v1/media/'),
            handler: 'StaleWhileRevalidate',
            options: {
              cacheName: 'relay-media',
              expiration: { maxEntries: 100, maxAgeSeconds: 7 * 24 * 60 * 60 },
              cacheableResponse: { statuses: [0, 200] },
            },
          },
          {
            // API responses are never cached: auth, timelines, Vault ciphertext, mutations.
            urlPattern: ({ url }) => url.pathname.startsWith('/api/'),
            handler: 'NetworkOnly',
          },
        ],
      },
    }),
  ],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  build: {
    // Never inline font binaries as data: URIs; the server CSP allows fonts only from 'self'.
    assetsInlineLimit: 0,
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: apiTarget,
        changeOrigin: true,
      },
      '/mcp': {
        target: apiTarget,
        changeOrigin: true,
      },
    },
  },
})
