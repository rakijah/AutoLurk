<h1 align="center">
  <img src="src/AutoLurk.Client/public/icon.svg" alt="" width="48" height="48" align="absmiddle">
  AutoLurk
</h1>

AutoLurk watches Twitch streams for you in the background and earns channel points, watch streaks and drops. It runs as a Docker container with a web interface.

> [!WARNING]
> AutoLurk is currently designed to be hosted on a home server. The web interface has no password and anyone who can reach it can control it and your linked Twitch accounts. Keep it inside your local network or VPN.


## Features

- A web interface, compatible with desktop and mobile
- Uses <20MB of memory
- Earn channel points (including bonus chests and raids), watch streaks and drops automatically
- Farm on multiple Twitch accounts at once, each with its own separate settings
- Receive notifications via [ntfy](https://ntfy.sh)
- An optional [browser extension](#browser-extension) that makes room right away for streams you watch yourself

## Screenshots

![The AutoLurk status page](assets/status_page.png)

<details>
<summary>More</summary>

![The AutoLurk campaigns page](assets/campaigns_page.png)

![The AutoLurk settings page](assets/settings_page.png)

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

## Browser extension

AutoLurk notices a stream you watch yourself by its channel points, which takes up to 6 minutes. With the extension for Chromium browsers (version 121 or newer) and Firefox (version 140 or newer), it notices within seconds when you open or close a stream in this browser. The toolbar button shows the watch slots of your accounts and can pause and resume mining. Its icon has a yellow dot while a stream in this browser is reported.

The files are attached to the [latest release](https://github.com/rakijah/AutoLurk/releases/latest):

- **Chrome, Edge, Brave and other Chromium browsers:** unpack `autolurk-chromium-<version>.zip` into a folder you keep. Open `chrome://extensions`, turn on **Developer mode**, click **Load unpacked** and select the folder.
- **Firefox:** open `autolurk-firefox-<version>.xpi` with Firefox.

Then click the extension's toolbar button and **Set up**, enter the address of your AutoLurk server and allow access to it. Reload Twitch tabs that were already open.

Firefox updates the extension by itself. Chromium browsers don't: to update it there, replace the contents of the folder with those of a newer release and click **Reload** on `chrome://extensions`.

It sends your Twitch user name and the channels you are watching to your AutoLurk server and nowhere else.

## Development

### Tech stack

- Backend: Go
- Frontend: Svelte 5 (TypeScript 6)

### Building

Requires Go 1.27 and Node.js 24 or newer.

Run the server, then the frontend with live reload on `http://localhost:5173`:

```sh
go run ./cmd/autolurk
```

```sh
cd src/AutoLurk.Client
npm ci
npm run dev
```

The server keeps its data in `data` in the current folder, or in the folder set with `AUTOLURK_DATA`. `npm run build` puts the frontend into `internal/server/wwwroot/dist`, which is built into the server binary. Set `AUTOLURK_WWWROOT` to a folder to serve the frontend from there instead.

`npm run build:extension` builds the browser extension into `src/AutoLurk.Client/dist-extension`, with a folder for Chromium and one for Firefox.

To build the Docker image locally:

```sh
docker compose up -d --build
```
