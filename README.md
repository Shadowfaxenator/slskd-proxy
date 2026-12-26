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
    IDLE_TIMEOUT=30m

Run docker compose up -d --build and open http://127.0.0.1:8080 on the host.
Use your existing slskd login. Point other clients at the proxy too.
Run docker compose logs -f proxy to see timeouts and failures.

## Without Docker

With Go 1.25.5 or later, export SLSKD_API_KEY in your shell and run
go test ./... then go run . from this directory. Defaults are
SLSKD_URL=http://127.0.0.1:5030, LISTEN=127.0.0.1:8080 and IDLE_TIMEOUT=30m.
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

After the last successful check the timer counts down to DELETE /api/v0/server.
Failed disconnects retry every 30 seconds. No transfer monitoring is performed.
Long requests, WebSocket messages and ongoing transfers do not extend the timer.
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
