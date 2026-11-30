# Push Lab

A small Web Push experiment: a React PWA and a Go API. The PWA can be backgrounded or closed. Delivery still happens, because the browser push service wakes the service worker and that worker calls `showNotification`. The open page is not part of that path.

```
PWA (Cloudflare Pages)          Go API (Cloud Run)            Push service
  subscribe  ----------------->  save the subscription
  close the app
  notify     ----------------->  VAPID-signed Web Push  --->  Chrome / Firefox / Safari
                                                                  |
                                                          starts public/sw.js
                                                                  |
                                                          showNotification()
```

Where the frontend is hosted does not matter, as long as it is HTTPS (localhost is fine for development) and the service worker is served from that same origin.

## What actually runs when the app is closed

`frontend/public/sw.js` is the whole closed-app feature. It handles:

- `push` — always calls `showNotification`. A push that does not show a notification gets the subscription revoked.
- `notificationclick` — focuses an open window or opens the app.
- `pushsubscriptionchange` — stores a rotated subscription back on the API.

Platform limits, which are outside this repo:

- Android Chrome can deliver after the app is swiped away. The push service is outside the page.
- Desktop Chrome, Edge, and Firefox deliver while the browser is still running in the background. Quitting the browser holds the message until the next launch, for up to `PUSH_TTL` (default 24 hours).
- iPhone and iPad deliver only to a Home Screen install, on iOS 16.4 or later. Install the PWA, open it from the Home Screen, and allow notifications there. A Safari tab will not receive the push.

## Run it locally

Two terminals from this directory:

```bash
make api
make web
```

The API listens on port 8080. The first local start writes a VAPID key pair to `backend/data/vapid.json` and reuses it. The web app is http://localhost:5173 and proxies `/api` to the API, so leave `frontend/public/config.json` with an empty `apiBaseUrl`.

Then:

1. Open http://localhost:5173 and tap **Enable notifications**.
2. Allow the browser prompt.
3. Tap **Send in 20 seconds**, then switch away or close the app. The API holds the request open, then asks the push service to wake `sw.js`.
4. Or, with the app already closed, broadcast from a terminal:

```bash
curl -s -X POST http://127.0.0.1:8080/api/notifications \
  -H 'content-type: application/json' \
  -d '{"title":"Still there","body":"Sent while the app was closed.","url":"/"}'
```

`make keys` prints a new key pair if you want to set `VAPID_PUBLIC_KEY` and `VAPID_PRIVATE_KEY` yourself. `.env.example` lists every variable. The process does not read a `.env` file; export the variables or set them on Cloud Run.

Set `NOTIFY_TOKEN` before the API is reachable by anyone else. The PWA has a field for the same value, sent as `X-Notify-Token`. Without the token, any client that can reach `POST /api/notifications` can push to every stored device.

## Deploy the API to Cloud Run

From this directory, with `gcloud` pointed at your project:

```bash
gcloud run deploy push-lab \
  --source backend \
  --region asia-east1 \
  --allow-unauthenticated \
  --max-instances 1 \
  --min-instances 1 \
  --set-env-vars "VAPID_SUBJECT=mailto:you@example.com,ALLOWED_ORIGINS=https://YOUR-PROJECT.pages.dev" \
  --set-secrets "VAPID_PUBLIC_KEY=vapid-public:latest,VAPID_PRIVATE_KEY=vapid-private:latest,NOTIFY_TOKEN=notify-token:latest"
```

`ALLOWED_ORIGINS` is the Pages origin, comma-separated if you have more than one. No trailing slash.

Create the three secrets from `make keys` and a token you choose. `VAPID_SUBJECT` is a real `mailto:` address or an `https://` URL of yours; push services put it on the signed request.

Cloud Run’s request timeout default (5 minutes) is enough. This API refuses delays over 60 seconds. Use a region near you. `asia-east1` is only an example.

Subscriptions are a JSON file on that one instance (`/tmp/web-push-subscriptions.json`). A second instance would not see them, and a new instance starts empty. `--max-instances 1` and `--min-instances 1` match that. Opening the PWA again re-saves the browser’s subscription. Replacing `store.FileStore` is the path to a shared database; the handlers only call `Upsert`, `Delete`, and `List`.

The container listens on `$PORT`. The Dockerfile is what Cloud Run builds from `backend/`.

## Deploy the PWA to Cloudflare Pages

Set the API origin before you ship:

```json
{
  "apiBaseUrl": "https://push-lab-xxxxx.asia-east1.run.app",
  "notifyToken": ""
}
```

`frontend/public/config.json` is fetched when the page loads, so it is not baked into the JavaScript bundle. Keep the token empty there; type it into the page or use curl. The file is public.

In the Pages project, set the root directory to `frontend`, the build command to `npm run build`, and the output directory to `dist`. Or from `frontend/` after a build:

```bash
npx wrangler pages deploy dist --project-name push-lab
```

`frontend/public/_headers` tells Pages not to cache `sw.js` or `config.json`, and sets a Content Security Policy that allows the page to call an HTTPS API.

Installability comes from `manifest.webmanifest` (`display: standalone`) plus the service worker. That standalone display is also what iOS requires before it will deliver push.

## API

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/health` | Liveness |
| `GET` | `/api/vapid-public-key` | Public key the page passes to `pushManager.subscribe` |
| `POST` | `/api/subscriptions` | Save a browser `PushSubscription` |
| `DELETE` | `/api/subscriptions` | `{ "endpoint" }` |
| `GET` | `/api/subscriptions` | `{ "count" }` only. Endpoints are not listed |
| `POST` | `/api/notifications` | Send |

A notification body:

```json
{
  "title": "Push Lab",
  "body": "Hello",
  "url": "/",
  "delaySeconds": 20,
  "subscription": { "endpoint": "https://fcm.googleapis.com/...", "keys": { "p256dh": "...", "auth": "..." } }
}
```

`url` is a path on the PWA, such as `/`. `delaySeconds` is optional, from 0 to 60. With no delay and a `subscription`, only that device is notified. Otherwise every stored device is notified, which is the closed-app path. Push endpoints must be HTTPS on Chrome (FCM), Firefox, Safari, or Windows. Anything else is rejected so this API cannot be aimed at an internal address. A `404` or `410` from the push service deletes that subscription.

`Urgency: high` and a 24-hour TTL are set so a sleeping device can still be woken, and a message can wait if it is offline.

## Tests

```bash
make test
```

The Go tests cover the subscription store, the VAPID signature and urgency headers, endpoint allow-listing, fan-out, expiry removal, the delayed send, CORS, and the notify token.
