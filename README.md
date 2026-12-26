# Desk Lights API

A Go and chi service that controls my Lotus Lantern desk lights (`ELK-BLEDOM0D`) over Bluetooth Low Energy. It talks to BlueZ through the system D-Bus.

## Run with Docker

The host needs BlueZ running (`systemctl status bluetooth`).

```sh
export LIGHTS_API_TOKEN="<at least 32 characters>"   # openssl rand -hex 32
export LIGHTS_UID="$(id -u)" LIGHTS_GID="$(id -g)"
docker compose up -d --build
```

The container mounts `/run/dbus` and runs without root or capabilities. `LIGHTS_UID` must be a user that exists on the host, because D-Bus drops connections from user IDs it does not know. `compose.yaml` turns off Docker's AppArmor profile for this container, because on Ubuntu that profile blocks D-Bus messages to BlueZ.

Port 8089 is open to the network, so other machines can call `http://origami-7:8089`. Every command needs the token, but the API has no TLS, so the token travels unencrypted. Do not expose the port to the internet.

## Endpoints

| Request | Result |
| --- | --- |
| `POST /lights/on` | Turns the lights on |
| `POST /lights/off` | Turns the lights off |
| `POST /lights/color` | Sets a color from `{"r": 128, "g": 0, "b": 255}` |
| `POST /lights/brightness` | Sets brightness from `{"brightness": 50}`, 1 to 100. Not yet verified on the lights |
| `GET /status` | Connection state and the last requested values |
| `GET /healthz` | `200` while the process runs, no token needed |
| `GET /readyz` | `200` while the lights are connected, no token needed |

```sh
curl -X POST http://127.0.0.1:8089/lights/color \
  -H "Authorization: Bearer $LIGHTS_API_TOKEN" \
  -d '{"r": 128, "g": 0, "b": 255}'
```

A successful response means BlueZ accepted the packet, not that the lights changed. The lights do not confirm commands, so `/status` reports what was last requested. Those values are `null` after a restart.

Commands are sent one at a time, at most 5 per second. A `503` means nothing was sent. A `504` means the packet may or may not have been sent.

The service checks the connection every 10 seconds, and scans and reconnects when it drops. While it is connected, the Lotus Lantern phone app probably cannot connect. Stop the container to use the app.

## Settings

| Variable | Default |
| --- | --- |
| `LIGHTS_API_TOKEN` | Required, at least 32 characters |
| `LIGHTS_LISTEN_ADDR` | `127.0.0.1:8089` |
| `LIGHTS_ADAPTER` | `hci0` |
| `LIGHTS_ADDRESS` | `BE:67:00:69:0E:9D` |
| `LIGHTS_TIMEOUT` | `10s`, at most `1m` |

## Tests

```sh
go test -race ./...
```

The Bluetooth test runs against a simulated BlueZ on a private D-Bus daemon. It is skipped when `dbus-daemon` is not installed, which is the default on macOS.

## Versioning

Set `VERSION` to the release version. A push to `main` publishes version, commit and `latest` image tags to GHCR. A pushed version tag must match `VERSION`.
