# slskd proxy

Connects slskd to Soulseek on demand. By default, it disconnects after 60 idle minutes once active uploads and downloads finish.

## Quick start

1. Copy [compose.yaml](compose.yaml) into Docker Compose or TOS 7 Container Manager.
2. Replace `media_default` with slskd’s Docker network. Set `SLSKD_URL` and a readwrite `SLSKD_API_KEY` inline.
3. Apply in TOS or run `docker compose up -d`.

Open `http://NAS-IP:8080/` for slskd or `/proxy/` for timers, transfers and **Connect / Disconnect**. Use your published port.

**Keep the dashboard on a trusted LAN.** Controls require no login. Disconnect can interrupt transfers. The next matching request reconnects, including background polling. Dashboard refreshes never reset the timer.
