// This worker only handles turn alerts. Guest sessions, invitations, the board
// and API traffic continue to use the live server.
self.addEventListener("push", event => {
  const data = event.data?.json();
  if (!data || typeof data.room !== "string" || !/^[a-z]{1,16}(-[a-z]{1,16}){3}$/.test(data.room)) return;
  const section = [4, 6, 7].includes(data.variant) ? "/experimental" : "";
  const path = section + "/room/" + data.room + "?turn-alert=1";
  event.waitUntil(self.registration.showNotification("Your turn in Azul", {
    body: "Open your game to draft tiles.",
    tag: "turn-" + data.room,
    icon: "/tile-192.png",
    data: { path },
  }));
});

self.addEventListener("notificationclick", event => {
  event.notification.close();
  const path = event.notification.data?.path;
  if (typeof path !== "string" || !/^\/(experimental\/)?room\/[a-z]{1,16}(-[a-z]{1,16}){3}\?turn-alert=1$/.test(path)) return;
  event.waitUntil((async () => {
    const url = new URL(path, self.location.origin);
    const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const pages = windows.filter(client => client.frameType === "top-level" && new URL(client.url).origin === url.origin);
    const existing = pages.find(client => new URL(client.url).pathname === url.pathname) ?? pages[0];
    if (existing) {
      try {
        const room = existing.url === url.href ? existing : await existing.navigate(url.href);
        if (room) return await room.focus();
      } catch {
        // The app may have closed between matching the window and focusing it.
      }
    }
    return self.clients.openWindow(url.href);
  })());
});
