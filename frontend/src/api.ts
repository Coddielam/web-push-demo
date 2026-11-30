export type LabConfig = {
  apiBaseUrl: string
  notifyToken: string
}

export type SubscriptionPayload = {
  endpoint: string
  keys: {
    p256dh: string
    auth: string
  }
}

export type NotifyResult = {
  sent: number
  failed: number
  removed: number
  targeted: number
}

const TOKEN_KEY = 'push-lab.notify-token.v1'

export function readSavedToken(): string {
  try {
    return localStorage.getItem(TOKEN_KEY) ?? ''
  } catch {
    return ''
  }
}

export function saveToken(token: string): void {
  try {
    localStorage.setItem(TOKEN_KEY, token)
  } catch {
    // Private mode can reject storage. The field still works for this page.
  }
}

export async function loadConfig(): Promise<LabConfig> {
  const response = await fetch('/config.json', { cache: 'no-store' })
  if (!response.ok) {
    throw new Error('Could not load config.json')
  }
  const data: unknown = await response.json()
  if (!data || typeof data !== 'object') {
    throw new Error('config.json is not an object')
  }
  const record = data as Record<string, unknown>
  return {
    apiBaseUrl: typeof record.apiBaseUrl === 'string' ? record.apiBaseUrl.replace(/\/$/, '') : '',
    notifyToken: typeof record.notifyToken === 'string' ? record.notifyToken : '',
  }
}

export function apiOrigin(config: LabConfig): string {
  return config.apiBaseUrl || 'http://127.0.0.1:8080'
}

export async function fetchPublicKey(config: LabConfig): Promise<string> {
  const data = await readJSON(config, '/api/vapid-public-key', { method: 'GET' })
  if (typeof data.publicKey !== 'string' || data.publicKey === '') {
    throw new Error('The API did not return a VAPID public key.')
  }
  return data.publicKey
}

export async function fetchCount(config: LabConfig): Promise<number> {
  const data = await readJSON(config, '/api/subscriptions', { method: 'GET' })
  return typeof data.count === 'number' ? data.count : 0
}

export async function saveSubscription(config: LabConfig, subscription: SubscriptionPayload): Promise<void> {
  await readJSON(config, '/api/subscriptions', {
    method: 'POST',
    body: JSON.stringify(subscription),
  })
}

export async function deleteSubscription(config: LabConfig, endpoint: string): Promise<void> {
  await readJSON(config, '/api/subscriptions', {
    method: 'DELETE',
    body: JSON.stringify({ endpoint }),
  })
}

export async function sendNotification(
  config: LabConfig,
  token: string,
  input: {
    title: string
    body: string
    url: string
    delaySeconds?: number
    subscription?: SubscriptionPayload
  },
): Promise<NotifyResult> {
  const headers = new Headers({ 'Content-Type': 'application/json' })
  if (token !== '') {
    headers.set('X-Notify-Token', token)
  }
  const timeout = input.delaySeconds && input.delaySeconds > 0 ? 90_000 : 20_000
  const response = await fetch(config.apiBaseUrl + '/api/notifications', {
    method: 'POST',
    headers,
    body: JSON.stringify(input),
    credentials: 'omit',
    signal: AbortSignal.timeout(timeout),
  })
  const data = await response.json().catch(() => ({}))
  if (!response.ok) {
    const message = data && typeof data.error === 'string' ? data.error : `Request failed (${response.status})`
    throw new Error(message)
  }
  return {
    sent: numberField(data, 'sent'),
    failed: numberField(data, 'failed'),
    removed: numberField(data, 'removed'),
    targeted: numberField(data, 'targeted'),
  }
}

async function readJSON(config: LabConfig, path: string, init: RequestInit): Promise<Record<string, unknown>> {
  const headers = new Headers(init.headers)
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  const response = await fetch(config.apiBaseUrl + path, {
    ...init,
    headers,
    credentials: 'omit',
    signal: init.signal ?? AbortSignal.timeout(20_000),
  })
  const data: unknown = await response.json().catch(() => ({}))
  if (!response.ok) {
    const message =
      data && typeof data === 'object' && typeof (data as { error?: unknown }).error === 'string'
        ? (data as { error: string }).error
        : `Request failed (${response.status})`
    throw new Error(message)
  }
  return data && typeof data === 'object' ? (data as Record<string, unknown>) : {}
}

function numberField(data: unknown, key: string): number {
  if (!data || typeof data !== 'object') {
    return 0
  }
  const value = (data as Record<string, unknown>)[key]
  return typeof value === 'number' ? value : 0
}
