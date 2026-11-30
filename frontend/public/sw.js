/* Push Lab service worker.
   The page does not need to be open. The browser push service starts this
   worker for a push event, and showNotification is what the user sees. */

self.addEventListener("install", (event) => {
  event.waitUntil(self.skipWaiting());
});

self.addEventListener("activate", (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener("push", (event) => {
  const payload = readPayload(event);
  event.waitUntil(
    self.registration.showNotification(payload.title, {
      body: payload.body,
      icon: "/icons/icon-192.png",
      badge: "/icons/badge-72.png",
      lang: "en",
      data: { url: payload.url },
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const target = new URL(safePath(event.notification.data && event.notification.data.url), self.location.origin).href;
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((windowClients) => {
      for (const client of windowClients) {
        if (client.url.startsWith(self.location.origin) && "focus" in client) {
          return client.focus();
        }
      }
      if (self.clients.openWindow) {
        return self.clients.openWindow(target);
      }
      return undefined;
    }),
  );
});

self.addEventListener("pushsubscriptionchange", (event) => {
  const options = event.oldSubscription && event.oldSubscription.options;
  if (!options || !options.applicationServerKey) {
    return;
  }
  event.waitUntil(replaceSubscription(event.oldSubscription, options));
});

function readPayload(event) {
  const fallback = {
    title: "Push Lab",
    body: "You have a notification.",
    url: "/",
  };
  if (!event.data) {
    return fallback;
  }
  try {
    const parsed = event.data.json();
    return {
      title: text(parsed.title, fallback.title),
      body: typeof parsed.body === "string" ? parsed.body : fallback.body,
      url: safePath(parsed.url),
    };
  } catch {
    const textBody = event.data.text();
    return textBody ? { ...fallback, body: textBody } : fallback;
  }
}

function text(value, fallback) {
  return typeof value === "string" && value.trim() ? value : fallback;
}

function safePath(value) {
  if (typeof value === "string" && value.startsWith("/") && !value.startsWith("//")) {
    return value;
  }
  return "/";
}

async function replaceSubscription(oldSubscription, options) {
  const subscription = await self.registration.pushManager.subscribe(options);
  const config = await fetch("/config.json", { cache: "no-store" }).then((response) => response.json());
  const base = typeof config.apiBaseUrl === "string" ? config.apiBaseUrl.replace(/\/$/, "") : "";
  await fetch(base + "/api/subscriptions", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(subscription),
  });
  if (oldSubscription && oldSubscription.endpoint && oldSubscription.endpoint !== subscription.endpoint) {
    await fetch(base + "/api/subscriptions", {
      method: "DELETE",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ endpoint: oldSubscription.endpoint }),
    });
  }
}
