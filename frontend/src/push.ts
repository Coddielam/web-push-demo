import type { SubscriptionPayload } from './api.ts'

export function supportsPush(): { ok: true } | { ok: false; reason: string } {
  if (!window.isSecureContext) {
    return { ok: false, reason: 'Push requires HTTPS, or localhost.' }
  }
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
    return {
      ok: false,
      reason:
        'This browser does not expose the Push API here. On iPhone or iPad, install the app to the Home Screen and open it from there.',
    }
  }
  return { ok: true }
}

export async function registerServiceWorker(): Promise<ServiceWorkerRegistration> {
  await navigator.serviceWorker.register('/sw.js', { scope: '/' })
  return navigator.serviceWorker.ready
}

export async function enablePush(publicKey: string): Promise<PushSubscription> {
  const registration = await navigator.serviceWorker.ready
  const permission = await Notification.requestPermission()
  if (permission !== 'granted') {
    throw new Error('Notification permission was not granted.')
  }
  const applicationServerKey = urlBase64ToUint8Array(publicKey)
  const existing = await registration.pushManager.getSubscription()
  if (existing) {
    const current = existing.options.applicationServerKey ?? null
    if (current && bytesEqual(current, applicationServerKey)) {
      return existing
    }
    await existing.unsubscribe()
  }
  return registration.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey,
  })
}

export async function disablePush(subscription: PushSubscription): Promise<void> {
  await subscription.unsubscribe()
}

export function toSubscriptionPayload(subscription: PushSubscription): SubscriptionPayload {
  const json = subscription.toJSON()
  const p256dh = json.keys?.p256dh
  const auth = json.keys?.auth
  if (!json.endpoint || !p256dh || !auth) {
    throw new Error('The browser returned an incomplete push subscription.')
  }
  return { endpoint: json.endpoint, keys: { p256dh, auth } }
}

export function pushServiceHost(endpoint: string): string {
  try {
    return new URL(endpoint).host
  } catch {
    return 'unknown push service'
  }
}

function urlBase64ToUint8Array(value: string): Uint8Array<ArrayBuffer> {
  const padded = value + '='.repeat((4 - (value.length % 4)) % 4)
  const base64 = padded.replace(/-/g, '+').replace(/_/g, '/')
  const raw = atob(base64)
  const bytes = new Uint8Array(raw.length)
  for (let index = 0; index < raw.length; index += 1) {
    bytes[index] = raw.charCodeAt(index)
  }
  return bytes
}

function bytesEqual(left: ArrayBuffer | null, right: Uint8Array): boolean {
  if (!left || left.byteLength !== right.byteLength) {
    return false
  }
  const view = new Uint8Array(left)
  for (let index = 0; index < view.length; index += 1) {
    if (view[index] !== right[index]) {
      return false
    }
  }
  return true
}
