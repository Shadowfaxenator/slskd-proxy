# slskd proxy

A single Go process with no third-party dependencies. Keep slskd running.
Use a normal slskd instance with a configured Soulseek account, default URL base
and a dedicated readwrite API key. To start slskd offline, set flags.no_connect
to true in slskd.yml. The proxy does nothing until the first matching request.

## Docker Compose

Unzip, enter slskd-proxy and create a private .env file beside compose.yaml.
Use the actual network name from docker network ls and your slskd service name.

    SLSKD_NETWORK=media_default
    SLSKD_URL=http://slskd:5030
    SLSKD_API_KEY=replace_with_your_key
    IDLE_TIMEOUT=60m
    WAIT_FOR_UPLOADS=true
    WAIT_FOR_DOWNLOADS=true

Run docker compose up -d --build and open http://127.0.0.1:8080 on the host.
Use your existing slskd login. Point other clients at the proxy too.
Run docker compose logs -f proxy to see timeouts and failures.

## Without Docker

With Go 1.25.5 or later, export SLSKD_API_KEY in your shell and run
go test ./... then go run . from this directory. Defaults are
SLSKD_URL=http://127.0.0.1:5030, LISTEN=127.0.0.1:8080 and IDLE_TIMEOUT=60m.
Use a direct upstream address, never the proxy itself. Prefer a trusted
local network or HTTPS for the upstream.

## Behavior

Every HTTP request, including the initial WebSocket handshake, triggers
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
directly to slskd. They run only after idle expiry. A transfer could still
start between a check and the disconnect. Long HTTP requests and WebSocket
messages do not extend the timer. Failed disconnects retry every 30 seconds.
Restarting the proxy loses its timer. Direct slskd traffic bypasses it.
A manual disconnect may be reversed by the next request.

Background polling, health probes and open tabs can prevent expiry or wake
slskd again. Close the tab to test with IDLE_TIMEOUT=1m. Optionally add this
line to .env to count only the home page and search submissions:

    ACTIVITY_REGEX=^(GET /|POST /api/v0/searches/?)$

The Go regex matches METHOD plus path without query. Other traffic passes
through unchanged, even offline. Include the home page if the UI disables
search while offline. Adjust for your actual browser paths. Recreate the
container after changing .env with docker compose up -d.

## Optional private-message email alerts

The proxy handles POST /hooks/slskd locally, without connecting to Soulseek
or resetting the idle timer. It sends the sender, timestamp and full message
to one fixed mailbox. Your mail provider will receive this content.

Generate a separate secret with `openssl rand -hex 32`. Add these lines to
the proxy's private .env file, replacing all placeholders. Keep both config
files out of version control. The sender must be an email address.

```dotenv
WEBHOOK_SECRET=replace_with_generated_secret
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_USERNAME=sender@gmail.com
SMTP_PASSWORD=replace_with_app_password
NOTIFY_EMAIL=recipient@example.com
```

For Gmail use an app password if available on your account. Other providers
must support SMTP AUTH PLAIN over verified TLS. Port 465 uses implicit TLS.
Other ports require STARTTLS. Leave WEBHOOK_SECRET unset to disable the endpoint.
Run `docker compose up -d --build` after updating the proxy.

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
