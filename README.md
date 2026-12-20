# AutoLurk

AutoLurk watches Twitch streams for you in the background and earns channel points, watch streaks and drops. It runs as a Docker container with a web interface.

> [!WARNING]
> AutoLurk is currently designed to be hosted on a home server. The web interface has no password and anyone who can reach it can control it and your linked Twitch accounts. Keep it inside your local network or VPN.

## Screenshots

![The AutoLurk status page](assets/status_page.png)

![The AutoLurk campaigns page](assets/campaigns_page.png)

![The AutoLurk settings page](assets/settings_page.png)

## Features

- Earn channel points (including bonus chests and raids), watch streaks and drops automatically
- Farm on multiple Twitch accounts at once, each with its own separate settings
- Receive notifications via [ntfy](https://ntfy.sh)

## Getting started

### Requirements

- Docker on an x86-64 or ARM64 machine: Linux, or Docker Desktop on Windows (WSL 2) or macOS
- A Twitch account

### Run with Docker Compose

```sh
mkdir autolurk && cd autolurk
curl -O https://raw.githubusercontent.com/rakijah/AutoLurk/main/compose.yaml
docker compose up -d
```

Open `http://<server>:<port>` and follow the login steps on the Status page.

To update:

```sh
docker compose pull
docker compose up -d
```

### Environment variables

To adjust these, create a file named `.env` in the same folder as `compose.yaml` and add one or more of these variables per line (e.g. `AUTOLURK_PORT=80`):

| Variable | Default | Description |
|---|---|---|
| `AUTOLURK_PORT` | `8080` | Port the web interface is published on |
| `AUTOLURK_BIND` | all addresses | Address the port is published on. Use `127.0.0.1` to allow access only from the machine AutoLurk runs on |
| `AUTOLURK_HOSTS` | `*` | Host names or IP addresses the web interface may be opened with, separated by `;` |
| `AUTOLURK_TZ` | `UTC` | Time zone (only used for log timestamps), must be a [TZ identifier](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones) |
| `AUTOLURK_TAG` | `latest` | Image tag to run, i.e. `latest`, `dev` or a specific version like `1.0.0` |

After updating `.env`, restart the server with `docker compose up -d` to make your changes take effect.

## Development

Requires the .NET 11 SDK and Node.js 24 or newer.

Run the server, then the frontend with live reload on `http://localhost:5173`:

```sh
dotnet run --project src/AutoLurk.Web
```

```sh
cd src/AutoLurk.Client
npm ci
npm run dev
```

`npm run build` puts the frontend into `src/AutoLurk.Web/wwwroot`, where the server picks it up.

To build the Docker image locally:

```sh
docker compose up -d --build
```
