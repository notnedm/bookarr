/// <reference lib="webworker" />
import { clientsClaim } from 'workbox-core'
import { ExpirationPlugin } from 'workbox-expiration'
import { cleanupOutdatedCaches, createHandlerBoundToURL, precacheAndRoute, type PrecacheEntry } from 'workbox-precaching'
import { createPartialResponse } from 'workbox-range-requests'
import { NavigationRoute, registerRoute } from 'workbox-routing'
import { NetworkFirst } from 'workbox-strategies'
import { AUDIO_CACHE } from './components/player/audioCache'

declare const self: ServiceWorkerGlobalScope & { __WB_MANIFEST: (string | PrecacheEntry)[] }

const API_CACHE = 'bookarr-api-v1'
// sw.js sits at the application root, below any URL base.
const api = `${new URL('./', self.location.href).pathname}api/`

void self.skipWaiting()
clientsClaim()

// The app shell.
cleanupOutdatedCaches()
precacheAndRoute(self.__WB_MANIFEST)
registerRoute(
  new NavigationRoute(createHandlerBoundToURL('index.html'), {
    denylist: [new RegExp(`^${api.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`)],
  }),
)

const isTrack = (path: string) => path.startsWith(`${api}v1/listen/`) && path.includes('/tracks/')

// Saved tracks play from the cache, ranges included; the rest from the network.
registerRoute(
  ({ url }) => isTrack(url.pathname),
  async ({ request }) => {
    const cache = await caches.open(AUDIO_CACHE)
    const saved = await cache.match(request.url, { ignoreVary: true })
    if (!saved) return fetch(request)
    return request.headers.has('range') ? createPartialResponse(request, saved) : saved
  },
)

// Streams, file transfers and secrets are never cached.
const uncached = /\/v1\/(events$|settings\/|preview\/)|\/download$/

registerRoute(
  ({ url, request, sameOrigin }) =>
    sameOrigin && request.mode !== 'navigate' && url.pathname.startsWith(api) && !isTrack(url.pathname) && !uncached.test(url.pathname),
  new NetworkFirst({
    cacheName: API_CACHE,
    networkTimeoutSeconds: 10,
    plugins: [new ExpirationPlugin({ maxEntries: 300, purgeOnQuotaError: true })],
  }),
)

// Signing out forgets the cached responses of that account.
registerRoute(
  ({ url }) => url.pathname === `${api}v1/auth/logout`,
  async ({ request }) => {
    const response = await fetch(request)
    if (response.ok) await caches.delete(API_CACHE)
    return response
  },
  'POST',
)
