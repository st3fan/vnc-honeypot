![Whitby Generating Station — VNC Honeypot](docs/night-shift.png)

A hardened, zero-dependency Go VNC honeypot that impersonates the **Whitby Generating Station** Hydro Control Panel SCADA HMI. It serves live simulated hydroelectric telemetry with interactive switches while logging every RFB request, auth attempt, keystroke, and UI click. See the [Full Documentation](docs/DOCUMENTATION.md) for CLI flags, local builds, and log schema.

## Docker Compose (Arcane)

```yaml
services:
  vnc-honeypot:
    image: ghcr.io/st3fan/vnc-honeypot:latest
    container_name: vnc-honeypot
    restart: unless-stopped
    user: "65532:65532"
    read_only: true
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
    pids_limit: 64
    mem_limit: 64m
    cpus: 0.5
    ports:
      - "${VNC_PORT:-5900}:5900"
    volumes:
      - vnc-honeypot-logs:/var/log/whitbypowerplant

volumes:
  vnc-honeypot-logs:
```

Runs in VNCAuth honeypot mode by default (accepts any password and logs every challenge/response, request, and click to both stdout and `/var/log/whitbypowerplant/honeypot.jsonl`). See [docs/DOCUMENTATION.md](docs/DOCUMENTATION.md) for full details.
