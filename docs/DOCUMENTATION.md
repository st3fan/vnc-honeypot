# Whitby Generating Station — Hydro Control Panel (VNC Honeypot)

A pure-Go (zero external dependencies) RFB/VNC honeypot server that impersonates the SCADA HMI for a fictional 3-unit hydroelectric power plant (**Whitby Generating Station**, 135 MW total rated capacity).

It renders live realistic telemetry, interactive switches, a live MW output trend chart, and an alarm log over VNC, while logging **every** RFB protocol request and user interaction to a structured JSONL file and stdout.

## Features

- **Zero external dependencies** — Go standard library only.
- **Broad VNC compatibility** — RFB 3.3 / 3.7 / 3.8 (including macOS Screen Sharing `RFB 003.889`), `None` and `VNCAuth` (DES bit-reversed challenge-response with optional `-accept-any-password` honeypot mode), `Raw` and `Zlib` encodings, and 8/16/32-bpp pixel format conversion.
- **Dirty-tile diffing** — sends only changed 64×64 tiles on incremental updates.
- **Realistic hydro plant simulation** (medium-head Francis turbines, 60 Hz grid):
  - 3 × 45 MW Francis units (180 RPM synchronous speed, 40-pole generator)
  - 13.8 kV generator bus, 230 kV grid tie bus, 60.00 Hz grid frequency
  - 148.4 m headwater / 102.2 m tailwater (~46.2 m net head)
  - Wicket gate opening (`0–100%`), flow rate (`m³/s`), power output (`MW`), governor oil pressure (`100–150 bar`), stator temp (`60–90°C` normal), bearing temp (`40–65°C` normal)
  - Turning off cooling pumps causes temperatures to climb until automatic high-temperature protection trips the units
- **Interactive switches**:
  - Per-unit `[-]` / `[+]` wicket gate controls (±10%) and `ONLINE` / `STOPPED` toggle
  - `SPILLWAY GATE`, `230KV GRID TIE`, `COOLING PUMPS`, `GOVERNOR MODE`, `AVR EXCITATION`, `ALARM ACK`
  - `EMERGENCY TRIP` (SCRAM) and `RESET TRIP`
- **Complete request & interaction logging** to both JSONL and stdout.

## Quick Start

```bash
go build -o whitbypowerplant ./cmd/whitbypowerplant
./whitbypowerplant -addr :5900 -log honeypot.jsonl
```

Connect with any VNC client:
- **macOS Screen Sharing**: `open vnc://127.0.0.1:5900`
- **TigerVNC / RealVNC / TightVNC**: connect to `127.0.0.1:5900`

### VNC Password Honeypot Mode

Offer VNCAuth, log every challenge/response, and still let callers in:

```bash
./whitbypowerplant -addr :5900 -auth vnc -password secret -accept-any-password=true -log honeypot.jsonl
```

### Render a PNG Snapshot

```bash
./whitbypowerplant -snapshot hmi_preview.png
```

## CLI Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-addr` | `:5900` | TCP listen address |
| `-log` | `honeypot.jsonl` | JSONL log file path |
| `-auth` | `none` | RFB auth mode: `none` or `vnc` |
| `-password` | `""` | Password used when `-auth=vnc` |
| `-accept-any-password` | `true` | In `-auth=vnc` mode, log attempt and grant access anyway |
| `-name` | `Hydro Control Panel - Whitby Generating Station` | VNC desktop name |
| `-tick` | `1s` | Simulation update interval |
| `-quiet-stdout` | `false` | Hide repetitive `framebuffer_update_request` and `pointer_move` lines from stdout (always saved to `-log`) |
| `-snapshot` | `""` | Render a single PNG frame and exit |

## JSONL Log Events

Each line in `honeypot.jsonl` is a JSON object with `ts`, `session_id`, `remote_addr`, `event`, and `details`:

- `server_start`, `server_stop`
- `connect`, `handshake`, `auth`, `client_init`
- `set_pixel_format`, `set_encodings`, `framebuffer_update_request`
- `key_event`, `pointer_event`, `ui_click`, `control_action`, `client_cut_text`
- `unknown_message`, `protocol_error`, `disconnect`

## Tests

```bash
go test -v -race ./...
```

## Docker (Hardened Scratch Image)

The [Dockerfile](../Dockerfile) builds a static, stripped, pure-Go binary into a `FROM scratch` image running as non-root UID/GID `65532:65532` with an immutable `0555` root-owned binary, no shell, no libc, no CA certificates, no DNS/network config, and zero required Linux capabilities. By default it runs in VNCAuth honeypot mode (`-auth vnc -accept-any-password=true`), logging every challenge/response and granting access anyway.

Prebuilt multi-arch (`linux/amd64`, `linux/arm64`) images are published to GitHub Container Registry:

- `ghcr.io/st3fan/vnc-honeypot:latest` (latest non-prerelease GitHub Release)
- `ghcr.io/st3fan/vnc-honeypot:0.1.0` (semver release tags, e.g. `:0.1.0`, `:0.1`)
- `ghcr.io/st3fan/vnc-honeypot:develop` (latest push to `main`)

Build locally:

```bash
docker build -t whitbypowerplant .
```

Run fully hardened in honeypot mode, logging only to stdout (read-only root filesystem, all capabilities dropped, no new privileges, PID/memory/CPU limits):

```bash
docker run --rm \
  --read-only \
  --cap-drop=ALL \
  --security-opt=no-new-privileges:true \
  --pids-limit=64 \
  --memory=64m \
  --cpus=0.5 \
  -p 127.0.0.1:5900:5900 \
  whitbypowerplant -addr :5900 -auth vnc -accept-any-password=true -log ""
```

Persist JSONL logs to a host directory owned by UID/GID `65532:65532`:

```bash
mkdir -p ./logs && chown 65532:65532 ./logs
docker run --rm \
  --read-only \
  --cap-drop=ALL \
  --security-opt=no-new-privileges:true \
  --pids-limit=64 \
  --memory=64m \
  --cpus=0.5 \
  -v "$(pwd)/logs:/var/log/whitbypowerplant" \
  -p 127.0.0.1:5900:5900 \
  whitbypowerplant
```

> **Networking note:** The image includes no outbound networking stack or CA certificates. Attach it only to an egress-blocked internal network or loopback port mapping (`-p 127.0.0.1:5900:5900`) when accepting VNC connections.
