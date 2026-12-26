# slskd proxy

Connects slskd to Soulseek on demand. By default, it disconnects after 60 idle minutes once active uploads and downloads finish.

## Quick start

1. Copy [compose.yaml](compose.yaml) into Docker Compose or TOS 7 Container Manager.
2. Set `SLSKD_API_KEY` to your slskd readwrite key.
3. Apply in TOS or run `docker compose up -d`.

Open `http://NAS-IP:8080/` for slskd or `/proxy/` for timers, transfers and **Connect / Disconnect**. Use your published port.

**Keep the dashboard on a trusted LAN.** Controls require no login. Disconnect can interrupt transfers. The next matching request reconnects, including background polling. Live updates use server-sent events at `/proxy/events` and never reset the timer.

The dashboard shows the last proxy connection request and idle timer reset with time, app name, direct client IP and request category. A reverse proxy or NAT may mask the original client. Restarting clears these records.

App names are best-effort guesses from known User-Agent markers. Override them by direct IP with `CLIENT_NAMES: '{"172.18.0.5":"Music server"}'`. Labels are public. Never put secrets in them.

## Environment variables

Set these under `environment` in Compose. Email alerts require a slskd `PrivateMessageReceived` webhook to `http://proxy:8080/hooks/slskd`.

| Variable | Docker default | Purpose |
| --- | --- | --- |
| `SLSKD_URL` | `http://slskd:5030` | Internal slskd address. |
| `SLSKD_API_KEY` | Required | Readwrite key for connection and transfer checks. |
| `LISTEN` | `:8080` | Address and port inside the container. |
| `IDLE_TIMEOUT` | `60m` | Time since the last matching request before disconnect checks begin. |
| `WAIT_FOR_UPLOADS` | `true` | Wait for active uploads before automatic disconnect. |
| `WAIT_FOR_DOWNLOADS` | `true` | Wait for active downloads before automatic disconnect. |
| `CLIENT_NAMES` | `{}` | JSON map of IP addresses to public dashboard labels (up to 32 characters). |
| `ACTIVITY_REGEX` | Empty | Go regex matching `METHOD /path`. Empty counts all proxied requests. |
| `WEBHOOK_SECRET` | Empty | Match slskd’s `X-Webhook-Secret` header. Use a separate 32+ character secret. Empty disables email. |
| `SMTP_HOST` | `smtp.gmail.com` | Outgoing mail server. |
| `SMTP_PORT` | `587` | Uses STARTTLS except on port `465`, which uses implicit TLS. |
| `SMTP_USERNAME` | Empty | Email login and sender address. |
| `SMTP_PASSWORD` | Empty | SMTP password or Gmail app password. |
| `NOTIFY_EMAIL` | Empty | Recipient of private-message alerts. |
