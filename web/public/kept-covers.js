// The covers of music kept on this device (web/src/modules/music/device.ts),
// also without a connection. Loaded into the service worker. A cover's
// address changes with the picture, so one kept is never old.
self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url)
  if (event.request.method !== 'GET' || url.origin !== self.location.origin || url.pathname !== '/api/m/music/rest/getCoverArt') return
  event.respondWith(caches.match(url.pathname + url.search, { cacheName: 'browsy-music-covers', ignoreVary: true }).then((kept) => kept ?? fetch(event.request), () => fetch(event.request)))
})
