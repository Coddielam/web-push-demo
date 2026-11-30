import { useEffect, useState } from 'react'
import {
  apiOrigin,
  deleteSubscription,
  fetchCount,
  fetchPublicKey,
  loadConfig,
  readSavedToken,
  saveSubscription,
  saveToken,
  sendNotification,
  type LabConfig,
  type NotifyResult,
} from './api.ts'
import {
  disablePush,
  enablePush,
  pushServiceHost,
  registerServiceWorker,
  supportsPush,
  toSubscriptionPayload,
} from './push.ts'

type Snapshot =
  | { phase: 'loading' }
  | { phase: 'unsupported'; reason: string }
  | { phase: 'error'; message: string }
  | {
      phase: 'ready'
      config: LabConfig
      publicKey: string
      permission: NotificationPermission
      subscription: PushSubscription | null
      serverCount: number
    }

type Notice = { kind: 'ok' | 'err'; text: string }

const DELAY_SECONDS = 20

export default function App() {
  const [snapshot, setSnapshot] = useState<Snapshot>({ phase: 'loading' })
  const [title, setTitle] = useState('Push Lab')
  const [body, setBody] = useState('This arrived after the app was backgrounded or closed.')
  const [token, setToken] = useState(readSavedToken)
  const [busy, setBusy] = useState<'enable' | 'disable' | 'send' | 'delay' | null>(null)
  const [notice, setNotice] = useState<Notice | null>(null)

  useEffect(() => {
    saveToken(token)
  }, [token])

  useEffect(() => {
    let cancelled = false
    async function load() {
      const support = supportsPush()
      if (!support.ok) {
        if (!cancelled) {
          setSnapshot({ phase: 'unsupported', reason: support.reason })
        }
        return
      }
      try {
        const [config, registration] = await Promise.all([loadConfig(), registerServiceWorker()])
        const existing = await registration.pushManager.getSubscription()
        const publicKeyPromise = fetchPublicKey(config)
        if (existing) {
          await saveSubscription(config, toSubscriptionPayload(existing))
        }
        const [publicKey, serverCount] = await Promise.all([publicKeyPromise, fetchCount(config)])
        if (cancelled) {
          return
        }
        setToken((current) => (current === '' ? config.notifyToken : current))
        setSnapshot({
          phase: 'ready',
          config,
          publicKey,
          permission: Notification.permission,
          subscription: existing,
          serverCount,
        })
      } catch (error) {
        if (!cancelled) {
          setSnapshot({ phase: 'error', message: friendlyError(error) })
        }
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [])

  async function onEnable() {
    if (snapshot.phase !== 'ready' || busy) {
      return
    }
    setBusy('enable')
    setNotice(null)
    try {
      const subscription = await enablePush(snapshot.publicKey)
      await saveSubscription(snapshot.config, toSubscriptionPayload(subscription))
      const serverCount = await fetchCount(snapshot.config)
      setSnapshot({ ...snapshot, permission: Notification.permission, subscription, serverCount })
      setNotice({
        kind: 'ok',
        text: 'This device is subscribed. Leave the app, then send a delayed notification or use curl.',
      })
    } catch (error) {
      setSnapshot({ ...snapshot, permission: Notification.permission })
      setNotice({ kind: 'err', text: friendlyError(error) })
    } finally {
      setBusy(null)
    }
  }

  async function onDisable() {
    if (snapshot.phase !== 'ready' || !snapshot.subscription || busy) {
      return
    }
    setBusy('disable')
    setNotice(null)
    const endpoint = snapshot.subscription.endpoint
    try {
      await disablePush(snapshot.subscription)
      await deleteSubscription(snapshot.config, endpoint)
      const serverCount = await fetchCount(snapshot.config)
      setSnapshot({ ...snapshot, subscription: null, permission: Notification.permission, serverCount })
      setNotice({ kind: 'ok', text: 'Notifications are off for this device.' })
    } catch (error) {
      setNotice({ kind: 'err', text: friendlyError(error) })
    } finally {
      setBusy(null)
    }
  }

  async function onSend(delaySeconds: number) {
    if (snapshot.phase !== 'ready' || !snapshot.subscription || busy) {
      return
    }
    const trimmedTitle = title.trim()
    if (trimmedTitle === '') {
      setNotice({ kind: 'err', text: 'Add a title before sending.' })
      return
    }
    setBusy(delaySeconds > 0 ? 'delay' : 'send')
    setNotice(
      delaySeconds > 0
        ? {
            kind: 'ok',
            text: `The API is holding this request for ${delaySeconds} seconds. Switch away or close the app now.`,
          }
        : null,
    )
    try {
      const result = await sendNotification(snapshot.config, token.trim(), {
        title: trimmedTitle,
        body: body.trim(),
        url: '/',
        delaySeconds,
        subscription: toSubscriptionPayload(snapshot.subscription),
      })
      const serverCount = await fetchCount(snapshot.config)
      setSnapshot({ ...snapshot, serverCount })
      setNotice({ kind: result.sent > 0 ? 'ok' : 'err', text: describeResult(result, delaySeconds > 0) })
    } catch (error) {
      const timedOut = error instanceof DOMException && error.name === 'TimeoutError'
      setNotice({
        kind: 'err',
        text: timedOut
          ? 'The request timed out. If you already left the app, the notification may still arrive.'
          : friendlyError(error),
      })
    } finally {
      setBusy(null)
    }
  }

  const ready = snapshot.phase === 'ready' ? snapshot : null
  const locked = busy !== null
  const subscribed = ready?.subscription != null

  return (
    <main>
      <header className="masthead">
        <p className="kicker">Web Push experiment</p>
        <h1>Push Lab</h1>
        <p className="lede">
          Subscribe this browser, then leave the app. A Go API asks the browser push service to wake the
          service worker, which shows the notification.
        </p>
      </header>

      {snapshot.phase === 'loading' ? <p className="panel quiet">Checking this browser and the API…</p> : null}
      {snapshot.phase === 'unsupported' ? (
        <p className="panel notice err" role="alert">
          {snapshot.reason}
        </p>
      ) : null}
      {snapshot.phase === 'error' ? (
        <section className="panel">
          <p className="notice err" role="alert">
            {snapshot.message}
          </p>
          <button type="button" onClick={() => window.location.reload()}>
            Try again
          </button>
        </section>
      ) : null}

      {ready ? (
        <>
          <section className="panel" aria-labelledby="device-heading">
            <h2 id="device-heading">This device</h2>
            <ul className="status">
              <StatusRow label="Service worker" value="Registered" tone="good" />
              <StatusRow label="Permission" value={permissionLabel(ready.permission)} tone={permissionTone(ready.permission)} />
              <StatusRow
                label="Subscription"
                value={ready.subscription ? `Active · ${pushServiceHost(ready.subscription.endpoint)}` : 'Off'}
                tone={ready.subscription ? 'good' : 'idle'}
              />
              <StatusRow
                label="Saved on the API"
                value={ready.serverCount === 1 ? '1 device' : `${ready.serverCount} devices`}
                tone={ready.serverCount > 0 ? 'good' : 'idle'}
              />
              <StatusRow label="VAPID public key" value={`…${ready.publicKey.slice(-8)}`} tone="idle" />
            </ul>
            {ready.permission === 'denied' ? (
              <p className="hint">
                Notifications are blocked for this site. Allow them in the browser site settings, then reload.
              </p>
            ) : null}
            <div className="actions">
              {subscribed ? (
                <button type="button" onClick={() => void onDisable()} disabled={locked}>
                  {busy === 'disable' ? 'Turning off…' : 'Turn off'}
                </button>
              ) : (
                <button type="button" className="primary" onClick={() => void onEnable()} disabled={locked}>
                  {busy === 'enable' ? 'Asking the browser…' : 'Enable notifications'}
                </button>
              )}
            </div>
            <p className={notice ? `notice ${notice.kind}` : 'notice'} role="status" aria-live="polite">
              {notice?.text ?? ''}
            </p>
          </section>

          <section className="panel" aria-labelledby="send-heading">
            <h2 id="send-heading">Send a notification</h2>
            <form
              onSubmit={(event) => {
                event.preventDefault()
                void onSend(0)
              }}
            >
              <label>
                Title
                <input value={title} onChange={(event) => setTitle(event.target.value)} maxLength={80} required />
              </label>
              <label>
                Body
                <textarea value={body} onChange={(event) => setBody(event.target.value)} maxLength={240} rows={3} />
              </label>
              <label>
                Notify token
                <input
                  value={token}
                  onChange={(event) => setToken(event.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="Only if the API was started with NOTIFY_TOKEN"
                />
              </label>
              <div className="actions">
                <button type="submit" className="primary" disabled={locked || !subscribed}>
                  {busy === 'send' ? 'Sending…' : 'Send now'}
                </button>
                <button type="button" disabled={locked || !subscribed} onClick={() => void onSend(DELAY_SECONDS)}>
                  {busy === 'delay' ? 'Waiting 20 seconds…' : 'Send in 20 seconds'}
                </button>
              </div>
            </form>
            <p className="hint">
              Send in 20 seconds keeps the API request open, then delivers after the wait. Switch apps or close
              this one as soon as you tap it. The page does not have to stay open.
            </p>
          </section>

          <section className="panel" aria-labelledby="closed-heading">
            <h2 id="closed-heading">When the app is closed</h2>
            <ol className="steps">
              <li>This page stores the browser push subscription on the API.</li>
              <li>The API signs a Web Push message with its VAPID key and posts it to the browser’s push service.</li>
              <li>That service starts the service worker, which calls showNotification. The open page is not involved.</li>
            </ol>
            <p className="hint">
              On iPhone and iPad this works for a Home Screen install on iOS 16.4 or later. Open the installed app
              and allow notifications there. A Safari tab will not receive the push.
            </p>
            <p className="hint">
              On Android, Chrome can still show it after the app is swiped away. On a computer, the browser has to
              keep running in the background; quitting it delays delivery until the next launch.
            </p>
            <CurlBlock origin={apiOrigin(ready.config)} hasToken={token.trim() !== ''} />
          </section>
        </>
      ) : null}
    </main>
  )
}

function StatusRow({ label, value, tone }: { label: string; value: string; tone: 'good' | 'warn' | 'idle' }) {
  return (
    <li>
      <span className={`lamp ${tone}`} aria-hidden="true" />
      <span className="status-label">{label}</span>
      <span className="status-value">{value}</span>
    </li>
  )
}

function CurlBlock({ origin, hasToken }: { origin: string; hasToken: boolean }) {
  const [copied, setCopied] = useState(false)
  const command = curlCommand(origin, hasToken)
  return (
    <div className="curl">
      <div className="curl-bar">
        <p>From another terminal, after this device is subscribed:</p>
        <button
          type="button"
          onClick={() => {
            void navigator.clipboard.writeText(command).then(
              () => {
                setCopied(true)
                window.setTimeout(() => setCopied(false), 2000)
              },
              () => setCopied(false),
            )
          }}
        >
          {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
      <pre>
        <code>{command}</code>
      </pre>
    </div>
  )
}

function permissionLabel(permission: NotificationPermission): string {
  if (permission === 'granted') {
    return 'Allowed'
  }
  if (permission === 'denied') {
    return 'Blocked'
  }
  return 'Not requested'
}

function permissionTone(permission: NotificationPermission): 'good' | 'warn' | 'idle' {
  if (permission === 'granted') {
    return 'good'
  }
  if (permission === 'denied') {
    return 'warn'
  }
  return 'idle'
}

function describeResult(result: NotifyResult, delayed: boolean): string {
  if (result.targeted === 0) {
    return 'The API had no subscriptions to notify.'
  }
  if (result.sent === 0 && result.removed > 0) {
    return 'The push service reported an expired subscription. Enable notifications again.'
  }
  if (result.sent === 0) {
    return 'The push service did not accept the message.'
  }
  const devices = result.sent === 1 ? '1 device' : `${result.sent} devices`
  const lead = delayed ? `Delivered to ${devices} after the wait.` : `Delivered to ${devices}.`
  return `${lead} The service worker posted the notification.`
}

function friendlyError(error: unknown): string {
  if (!(error instanceof Error)) {
    return 'Something went wrong.'
  }
  if (error.message === 'Failed to fetch') {
    return 'Cannot reach the API. Start the Go server on port 8080, or set apiBaseUrl in config.json.'
  }
  return error.message
}

function curlCommand(origin: string, hasToken: boolean): string {
  const tokenHeader = hasToken ? " \\\n  -H \"x-notify-token: $NOTIFY_TOKEN\"" : ''
  return `curl -s -X POST ${origin}/api/notifications \\
  -H 'content-type: application/json'${tokenHeader} \\
  -d '{"title":"Still there","body":"Sent while the app was closed.","url":"/"}'`
}
