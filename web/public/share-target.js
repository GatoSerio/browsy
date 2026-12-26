// Receives files and text shared to the installed app from another app's
// Share menu (Web Share Target). Loaded into the service worker before
// Workbox, so it sees the POST first. The shared items are kept in the
// browser's own cache until the /share page saves or drops them; nothing is
// sent to the server until the user picks a folder.
const SHARE_CACHE = 'browsy-share'

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url)
  if (event.request.method !== 'POST' || url.origin !== self.location.origin || url.pathname !== '/share-target') return
  event.respondWith(
    (async () => {
      try {
        const form = await event.request.formData()
        const cache = await caches.open(SHARE_CACHE)
        for (const key of await cache.keys()) await cache.delete(key)
        const files = []
        let i = 0
        for (const f of form.getAll('files')) {
          if (!(f instanceof File)) continue
          const path = `/share-target/file/${i++}`
          // The sender's type is not kept: the /share page takes types from
          // names, and previews only raster pictures.
          await cache.put(path, new Response(f, { headers: { 'Content-Type': 'application/octet-stream' } }))
          files.push({ path, name: f.name || `shared-${i}`, size: f.size, lastModified: f.lastModified })
        }
        const field = (k) => (typeof form.get(k) === 'string' ? form.get(k).trim() : '')
        const meta = { files, title: field('title'), text: field('text'), url: field('url'), at: Date.now() }
        await cache.put('/share-target/meta', new Response(JSON.stringify(meta), { headers: { 'Content-Type': 'application/json' } }))
        return Response.redirect('/share', 303)
      } catch {
        return Response.redirect('/share?failed=1', 303)
      }
    })(),
  )
})
