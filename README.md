# slskd proxy

A single Go process with no third-party dependencies. Keep slskd running.
Use a normal slskd instance with a configured Soulseek account, default URL base
and a dedicated readwrite API key. To start slskd offline, set flags.no_connect
to true in slskd.yml. The proxy does nothing until the first matching request.

## Docker Compose

Paste [compose.yaml](compose.yaml) into TOS 7 Container Manager → Projects →
Add → Create YAML File. All settings are inline. No separate environment file
or local build is required for a published image.

1. For a private GHCR image, sign in to ghcr.io on the NAS with your GitHub
   username and a classic personal access token with read:packages access.
   Keep the registry token in the registry login settings.
2. Replace media_default with the network slskd already uses. Set SLSKD_URL
   to its internal address and replace SLSKD_API_KEY with its readwrite key.
3. Validate and apply. Open http://NAS-IP:8080 and use your slskd login.
   The port binds all interfaces. Restrict access to your trusted LAN.
   Keep the populated YAML private. Container administrators can read these
   values. Escape literal dollar signs in Compose values as $$.

For CLI deployment use docker compose pull followed by docker compose up -d.
The image workflow builds for Linux amd64 and arm64 on pushes to main,
tagged latest and with the full commit SHA. To build locally instead,
replace the image line with `build: .` in a checkout of this repository.

## Proxy dashboard

Open **http://NAS-IP:8080/proxy/** using your published host port (for
example, `http://192.168.1.123:5032/proxy/` with `5032:8080`). The root
path still opens slskd. The dashboard and its controls **require no login**. Anyone who can reach
the proxy can control the connection. Restrict it to your trusted LAN.

- **Connect** logs in to Soulseek and starts the idle timer.
- **Disconnect** asks for confirmation, then immediately disconnects and
  cancels the timer. This can interrupt transfers. The next matching request
  (including background polling from an open slskd tab) can reconnect.
- **Refresh** and `GET /proxy/status` only read status.

The idle countdown switches to a retry countdown when disconnect is deferred.
The page also shows proxy uptime, last matching request, login state, active
transfer counts and which directions delay disconnect. A dash means no
reading is available. The visible page refreshes every five seconds. Upstream
readings are cached for 15 seconds across tabs. Viewing the dashboard does
not connect to Soulseek or reset the timer. Following **Open slskd** can do both.

## Without Docker

With Go 1.25.5 or later, export SLSKD_API_KEY in your shell and run
go test ./... then go run . from this directory. Defaults are
SLSKD_URL=http://127.0.0.1:5030, LISTEN=127.0.0.1:8080 and IDLE_TIMEOUT=60m.
Use a direct upstream address, never the proxy itself. Prefer a trusted
local network or HTTPS for the upstream.

## Behavior

Every matching proxied HTTP request, including the initial WebSocket handshake, triggers
GET /api/v0/server. If offline the proxy sends PUT and waits for isLoggedIn
before forwarding. Checks are serialized. Each check has a 30 second timeout
after acquiring the lock. A failure returns 502. The control key is used only
for those internal calls and DELETE. Ordinary requests retain caller credentials.
Anyone reaching the proxy can trigger login before slskd authenticates them.
Keep it private or put authentication in front of it. If the key is wrong,
use the original slskd URL to fix it.

After 60 minutes without a matching request, the proxy checks uploads and
downloads before sending DELETE /api/v0/server. Both checks default to true.
Set WAIT_FOR_UPLOADS or WAIT_FOR_DOWNLOADS to false to skip that direction.
An existing IDLE_TIMEOUT in your environment overrides the new default.

Initializing and InProgress transfers postpone disconnect. Requested, queued
and completed files do not. The proxy checks again every 30 seconds until
clear. A failed status check keeps the connection open for another attempt.
A new matching request restarts the full idle timeout. Transfer checks go
directly to slskd. The timer checks at expiry. The dashboard can read counts independently. A transfer could still
start between a check and the disconnect. Long HTTP requests and WebSocket
messages do not extend the timer. Failed disconnects retry every 30 seconds.
Restarting the proxy loses its timer. Direct slskd traffic bypasses it.
A manual disconnect may be reversed by the next request.

Background polling, health probes and open tabs can prevent expiry or wake
slskd again. Close the tab to test with IDLE_TIMEOUT=1m. Optionally set this
value in the Compose environment to count only the home page and search submissions:

    ACTIVITY_REGEX: '^(GET /|POST /api/v0/searches/?)$$'

The Go regex matches METHOD plus path without query. Other traffic passes
through unchanged, even offline. Include the home page if the UI disables
search while offline. Adjust for your actual browser paths. Recreate the
container after changing settings with docker compose up -d.

## Optional private-message email alerts

The proxy handles POST /hooks/slskd locally, without connecting to Soulseek
or resetting the idle timer. It sends the sender, timestamp and full message
to one fixed mailbox. Your mail provider will receive this content.

Generate a separate secret with `openssl rand -hex 32`. Update these existing entries in
the proxy’s Compose environment, replacing all placeholders. Keep both config
files out of version control. The sender must be an email address.

```yaml
WEBHOOK_SECRET: "replace_with_generated_secret"
SMTP_HOST: "smtp.gmail.com"
SMTP_PORT: "587"
SMTP_USERNAME: "sender@gmail.com"
SMTP_PASSWORD: "replace_with_app_password"
NOTIFY_EMAIL: "recipient@example.com"
```

For Gmail use an app password if available on your account. Other providers
must support SMTP AUTH PLAIN over verified TLS. Port 465 uses implicit TLS.
Other ports require STARTTLS. Leave WEBHOOK_SECRET unset to disable the endpoint.
Run `docker compose up -d` after updating the proxy.

Merge this into slskd.yml and restart slskd. Use the same literal secret in
both places. The hostname proxy assumes the shared Docker network in compose.yaml.
Use HTTPS if the webhook crosses an untrusted network.

```yaml
integrations:
  webhooks:
    email_pm:
      on:
        - PrivateMessageReceived
      call:
        url: http://proxy:8080/hooks/slskd
        headers:
          - name: X-Webhook-Secret
            value: "replace_with_generated_secret"
      timeout: 20000
      retry:
        attempts: 3
```

A successful SMTP handoff returns HTTP 204. HTTP 401 means a secret mismatch,
400 means an invalid event, and 502 means SMTP delivery failed. A duplicate
in progress returns 503. The last 1,024 successful event IDs are remembered
in memory only. Retries after a restart or an ambiguous SMTP failure can
produce duplicates. Only messages received by slskd can trigger alerts.
