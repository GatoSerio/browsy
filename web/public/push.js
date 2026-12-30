// Notices from Browsy (internal/push), also when it is closed. Loaded into
// the service worker. What they say comes sealed from the server.
self.addEventListener('push', (event) => {
  let n = {}
  try {
    n = event.data.json()
  } catch {
    /* shown all the same: browsers want each one to be seen */
  }
  event.waitUntil(self.registration.showNotification(n.title || 'Browsy', { body: n.body || '', tag: n.tag || undefined, icon: '/icon-192.png', data: { path: n.path || '/' } }))
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  const path = event.notification.data?.path
  event.waitUntil(
    (async () => {
      const open = await self.clients.matchAll({ type: 'window' })
      // One that plays or edits something isn't taken from what it does.
      const page = open.find((c) => c.focused) ?? open[0]
      if (page && !path) return page.focus()
      const url = new URL(path || '/', self.location.origin)
      if (url.origin !== self.location.origin) return
      const there = open.find((c) => c.url === url.href)
      return there ? there.focus() : self.clients.openWindow(url.href)
    })(),
  )
})
