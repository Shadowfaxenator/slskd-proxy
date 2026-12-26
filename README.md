# slskd proxy

Connects slskd to Soulseek on demand. By default, it disconnects after 60 idle minutes once active uploads and downloads finish.

## Quick start

1. Copy [compose.yaml](compose.yaml) into Docker Compose or TOS 7 Container Manager.
2. Set `SLSKD_API_KEY` to your slskd readwrite key.
3. Apply in TOS or run `docker compose up -d`.

Open `http://NAS-IP:8080/` for slskd or `/proxy/` for timers, transfers and **Connect / Disconnect**. Use your published port.

**Keep the dashboard on a trusted LAN.** Controls require no login. Disconnect can interrupt transfers. The next matching request reconnects. Live updates use server-sent events at `/proxy/events` and never reset the timer.

Recent requests group matching methods, route categories and decisions with a count and latest timestamp. Counts reset on eviction or restart. Activity records contain no client IPs or app names.

## Connection time

**Connected today** and **Daily average** measure real Soulseek login time, even with the dashboard closed. The average includes observed days in the last 30 calendar days, including partial days and zero-use days. Tracking starts on upgrade. Status checks never wake Soulseek. Totals accrue from the last verified login state until a change is detected. Missed webhooks can skew the estimate. Time while the proxy is stopped is excluded.

The Compose volume `proxy_stats:/stats` saves daily totals every five minutes and on login state changes. Keep this volume when recreating the container. Choose your timezone before starting.

## Connection rules

The proxy verifies login at startup, on connection webhooks and every 15 minutes as a fallback. Set `STATUS_POLL_INTERVAL: "0"` to disable scheduled status checks. With no fallback, missed external changes can go undetected until the next event or manual refresh.

Opening the dashboard or pressing **Refresh** checks login and transfers once. Live updates reuse cached data. Use Refresh for current transfer counts. Active requests and idle expiry still perform their required checks.

An online session without a timer gets the full idle timeout from detection. External logout clears the timer. Checks never extend a running timer. Activity sent directly to slskd cannot reset it. Active transfer protection still applies.

**Smart mode** forwards all requests. Opening the UI, polling status, viewing history, rescanning shares and reconnecting WebSockets leave the timer alone. In smart mode, successful proxied GETs to `/api/v0/server` and `/api/v0/application` report connected and logged in so clients can submit searches while offline. The dashboard, direct slskd API and WebSocket events show real status. Errors pass through. If slskd disables search while offline, press **Connect** on the dashboard first. API clients can submit searches directly.

- `smart` (default) wakes and resets the timer only for enabled actions below.
- `all` restores automatic login for every proxied request. Use it for clients that require an online status before searching.
- `observe` behaves like `all` and marks requests that smart mode would ignore in **Recent requests**.
- `custom` uses `ACTIVITY_REGEX`. An existing nonempty regex without an explicit mode keeps this behavior.

Explicit connect and disconnect commands work in every mode. Passive means forwarded without automatic login. The in-memory history omits query strings, raw headers and request bodies.

## Optional instant updates

Add these events to your existing slskd webhook or merge this into slskd.yml. Match the proxy’s `WEBHOOK_SECRET`. Connection events trigger immediate status verification even with the dashboard closed. SMTP is optional. Keep `PrivateMessageReceived` in the same list if using email alerts.

```yaml
integrations:
  webhooks:
    proxy:
      on:
        - SoulseekClientConnected
        - SoulseekClientDisconnected
      call:
        url: http://proxy:8080/hooks/slskd
        headers:
          - name: X-Webhook-Secret
            value: "replace-with-your-existing-webhook-secret"
```

## Environment variables

Set these under `environment` in Compose. Email alerts require a slskd `PrivateMessageReceived` webhook to `http://proxy:8080/hooks/slskd`.

| Variable | Docker default | Purpose |
| --- | --- | --- |
| `SLSKD_URL` | `http://slskd:5030` | Internal slskd address. |
| `SLSKD_API_KEY` | Required | Readwrite key for connection and transfer checks. |
| `TZ` | `UTC` | Calendar day timezone, e.g. `Asia/Nicosia`. |
| `STATS_FILE` | `/stats/daily.json` | Daily totals file. Empty disables persistence. |
| `LISTEN` | `:8080` | Address and port inside the container. |
| `STATUS_POLL_INTERVAL` | `15m` | Fallback login check interval. Use `0` for no scheduled checks. |
| `IDLE_TIMEOUT` | `60m` | Time since the last matching request before disconnect checks begin. |
| `WAIT_FOR_UPLOADS` | `true` | Wait for active uploads before automatic disconnect. |
| `WAIT_FOR_DOWNLOADS` | `true` | Wait for active downloads before automatic disconnect. |
| `REPORT_CONNECTED` | `true` | Compatibility status for smart mode. Set to `false` for actual status. |
| `ACTIVITY_MODE` | `smart` | Connection rules above. |
| `WAKE_ON_WEB_UI` | `false` | Browser navigation to `/` with `Sec-Fetch-Mode: navigate`. |
| `WAKE_ON_SEARCH` | `true` | Submit a new search. |
| `WAKE_ON_DOWNLOAD` | `true` | Queue individual or batch downloads. |
| `WAKE_ON_BROWSE` | `true` | Browse a peer, request a directory or fetch peer info. |
| `WAKE_ON_MESSAGE` | `true` | Send private or room messages or join a room. |
| `ACTIVITY_HISTORY_SIZE` | `50` | Request groups to retain (0–500). Zero disables history. |
| `ACTIVITY_REGEX` | Empty | Required in custom mode. Go regex matching `METHOD /path`. |
| `WEBHOOK_SECRET` | Empty | Match slskd’s `X-Webhook-Secret` header. Use a separate 32+ character secret. Empty disables all webhooks. |
| `SMTP_HOST` | `smtp.gmail.com` | Outgoing mail server. |
| `SMTP_PORT` | `587` | Uses STARTTLS except on port `465`, which uses implicit TLS. |
| `SMTP_USERNAME` | Empty | Email login and sender address. |
| `SMTP_PASSWORD` | Empty | SMTP password or Gmail app password. |
| `NOTIFY_EMAIL` | Empty | Recipient of private-message alerts. |
