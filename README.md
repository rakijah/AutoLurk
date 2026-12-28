<h1 align="center">
  <img src="src/frontend/public/icon.svg" alt="" width="48" height="48" align="absmiddle">
  AutoLurk
</h1>

AutoLurk watches Twitch streams for you in the background and earns channel points, watch streaks and drops. It runs as a Docker container with a web interface.

## Features

- A web interface, compatible with desktop and mobile
- Uses <20MB of memory
- Earn channel points (including bonus chests and raids), watch streaks and drops automatically
- Farm on multiple Twitch accounts at once, each with its own separate settings
- Receive notifications via [ntfy](https://ntfy.sh)
- An optional [browser extension](#optional-companion-browser-extension) that shows the miners' status and improves how fast streams you watch yourself are recognized

## Screenshots

![The AutoLurk status page](assets/status_page.png)

<details>
<summary>More</summary>

![The AutoLurk campaigns page](assets/campaigns_page.png)

![The AutoLurk account settings page](assets/settings_page.png)

![The AutoLurk global settings page](assets/global_settings_page.png)

</details>

## Getting started

### Requirements

- Docker on an x86-64, ARM64 or 32-bit ARM (ARMv6, ARMv7) machine: Linux, or Docker Desktop on Windows (WSL 2) or macOS
- A Twitch account

### Run with Docker Compose

```sh
mkdir autolurk && cd autolurk
curl -O https://raw.githubusercontent.com/rakijah/AutoLurk/main/compose.yaml
docker compose up -d
```

Open `http://<server>:8080` and follow the login steps on the Status page.

To update:

```sh
docker compose pull
docker compose up -d
```

### Environment variables

To adjust these, download the example file as `.env` into the same folder as `compose.yaml`, then uncomment and change the lines you need (e.g. `AUTOLURK_PORT=80`):

```sh
curl -o .env https://raw.githubusercontent.com/rakijah/AutoLurk/main/.env.example
```

| Variable | Default | Description |
|---|---|---|
| `AUTOLURK_PORT` | `8080` | Port the web interface is published on |
| `AUTOLURK_BIND` | all addresses | Address the port is published on. Use `127.0.0.1` to allow access only from the machine AutoLurk runs on |
| `AUTOLURK_HOSTS` | `*` | Host names or IP addresses the web interface may be opened with, separated by commas. `*.example.com` allows every subdomain of `example.com` |
| `AUTOLURK_TZ` | `UTC` | Time zone (only used for log timestamps), must be a [TZ identifier](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones) |
| `AUTOLURK_TAG` | `latest` | Image tag to run, i.e. `latest`, `dev` or a specific version like `1.0.0` |

After updating `.env`, restart the server with `docker compose up -d` to make your changes take effect.

### Password

You can set a password for the web interface in the Global Settings.

If you forget the password you set, you can reset it by deleting `auth.json`:

```sh
docker compose stop
docker run --rm -v autolurk_data:/data alpine rm /data/auth.json
docker compose start
```

## Optional companion browser extension

AutoLurk notices a stream you watch yourself by its channel points, which takes up to 6 minutes. The extension reports streams you have open to the miner to reduce this delay to a few seconds.

In addition, the extension's popup menu shows the watch slots of your accounts and can pause and resume mining.

![The popup menu of the AutoLurk browser extension](assets/extension_popup.png)

The extension's anonymous mode keeps streams you watch yourself from earning drops, channel points and watch streaks, or both, so they don't get in the way of the miner.

> [!NOTE]
> Disabling drops accesses the video stream as if you were logged out, meaning you are limited to 1080p at most and see ads even when you are subscribed.

### Installation

The files are attached to the [latest release](https://github.com/rakijah/AutoLurk/releases/latest):

- **Chrome, Edge, Brave and other Chromium browsers:** unpack `autolurk-chromium-<version>.zip` into a folder you keep. Open `chrome://extensions`, turn on **Developer mode**, click **Load unpacked** and select the folder.
- **Firefox:** open `autolurk-firefox-<version>.xpi` with Firefox.

After that, click on the extension's toolbar button, then **Set up**. Enter the address of your AutoLurk server (including the port) and its password (if set), and allow access to it if asked.

### Updating

The extension supports auto-updates on Firefox. If you use a Chromium-based browser, you will have to update manually: replace the contents of the folder with those of a newer release, open `chrome://extensions` and click **Reload**.

## Development

### Tech stack

- Backend: Go
- Frontend: Svelte 5 (TypeScript 6)

### Building

Requires Go 1.27 and Node.js 24 or newer.

Run the server, then the frontend with live reload on `http://localhost:5173`:

```sh
cd src/backend
go run ./cmd/autolurk
```

```sh
cd src/frontend
npm ci
npm run dev
```

The server keeps its data in `data` in the current folder, or in the folder set with `AUTOLURK_DATA`. `npm run build` puts the frontend into `src/backend/internal/server/wwwroot/dist`, which is built into the server binary. Set `AUTOLURK_WWWROOT` to a folder to serve the frontend from there instead.

`npm run build:extension` builds the browser extension into `src/frontend/dist-extension`, with a folder for Chromium and one for Firefox.

To build the Docker image locally:

```sh
docker compose up -d --build
```
