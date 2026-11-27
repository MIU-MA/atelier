const CACHE = 'atelier-shell-v2';
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(keys.filter(key => key.startsWith('atelier-shell-') && key !== CACHE).map(key => caches.delete(key)))).then(() => self.clients.claim()));
});
self.addEventListener('fetch', event => {
  const url = new URL(event.request.url);
  if (event.request.method !== 'GET' || url.origin !== self.location.origin) return;
  if (!url.pathname.startsWith('/assets/') && url.pathname !== '/') return;
  event.respondWith((async () => {
    const cache = await caches.open(CACHE);
    const key = url.pathname;
    try {
      const response = await fetch(event.request);
      if (response.ok) {
        try {
          if (key.startsWith('/assets/')) {
            const keys = (await cache.keys()).filter(req => new URL(req.url).pathname.startsWith('/assets/'));
            for (const old of keys.slice(0, Math.max(0, keys.length - 5))) await cache.delete(old);
          }
          await cache.put(key,response.clone());
        } catch {}
      }
      return response;
    } catch {
      return (await cache.match(key)) || Response.error();
    }
  })());
});
