const CACHE_NAME = 'gate-v1';

self.addEventListener('install', (event) => {
    self.skipWaiting();
});

self.addEventListener('activate', (event) => {
    event.waitUntil(self.clients.claim());
});

self.addEventListener('fetch', (event) => {
    // Не перехватываем SSE-поток, POST-запросы и API
    if (
        event.request.method !== 'GET' ||
        event.request.headers.get('accept')?.includes('text/event-stream') ||
        event.request.url.includes('/chat/') ||
        event.request.url.includes('/cam1.jpg')
    ) {
        return;
    }

    event.respondWith(fetch(event.request));
});
