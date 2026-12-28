// Tells the background script which live channel the player of this tab plays.

const START_DELAY = 10_000;
// First parts of an address that aren't channels.
const PAGES = ['directory', 'downloads', 'drops', 'inventory', 'jobs', 'search', 'settings', 'subscriptions', 'turbo', 'videos', 'wallet'];

const NO_TOGGLES = { noDrops: false, noPoints: false };

async function readToggles() {
  try {
    return await chrome.storage.local.get(NO_TOGGLES);
  } catch {
    return NO_TOGGLES;
  }
}

// The toggles apply to the whole life of a page.
let toggles = null;
const togglesRead = readToggles().then((stored) => {
  toggles = stored;
  sendToggles();
  // The script in the page may start after this one.
  document.addEventListener('autolurk-ready', sendToggles);
});

function sendToggles() {
  document.dispatchEvent(new CustomEvent('autolurk-toggles', { detail: JSON.stringify(toggles) }));
}

async function reloadIfChanged() {
  await togglesRead;
  const { noDrops, noPoints } = await readToggles();
  if (noDrops !== toggles.noDrops || noPoints !== toggles.noPoints) location.reload();
}

function channelOf(path) {
  const match = /^\/(?:popout\/(\w+)\/player|moderator\/(\w+)|(\w+))\/?$/.exec(path);
  const channel = (match?.[1] ?? match?.[2] ?? match?.[3])?.toLowerCase();
  return channel && !PAGES.includes(channel) ? channel : null;
}

// Playing videos, and the channel each video played last.
const playing = new Map();
const channels = new WeakMap();
let reported = '';

function onPlaying(video) {
  if (playing.has(video)) return;
  // The mini-player continues a channel on other pages.
  const channel = channelOf(location.pathname) ?? channels.get(video);
  if (!channel) return;
  if (!channels.has(video)) {
    // Events of a player that was taken out of the page only reach the player itself.
    for (const type of ['pause', 'ended', 'emptied']) video.addEventListener(type, onStopped);
  }
  channels.set(video, channel);
  playing.set(video, { channel, since: Date.now() });
  setTimeout(report, START_DELAY + 100);
  report();
}

function onStopped(event) {
  if (playing.delete(event.target)) report();
}

function state() {
  const active = new Set();
  const starting = new Set();
  for (const [video, { channel, since }] of playing) {
    if (video.paused) playing.delete(video);
    // Recordings have a length, streams don't.
    else if (video.duration > 1e9) (Date.now() - since >= START_DELAY ? active : starting).add(channel);
  }
  const login = /(?:^|; )login=(\w+)/.exec(document.cookie)?.[1]?.toLowerCase() ?? null;
  return { login, channels: [...active], starting: [...starting].filter((c) => !active.has(c)), ...toggles };
}

async function report() {
  // The message about a closed page has to go out at once.
  if (!toggles) await togglesRead;
  const current = state();
  const key = JSON.stringify(current);
  if (key === reported) return;
  reported = key;
  try {
    await chrome.runtime.sendMessage({ type: 'playing', ...current });
  } catch {
    // The extension was updated or removed. The next report comes from a reloaded page.
  }
}

document.addEventListener('playing', (e) => e.target instanceof HTMLVideoElement && onPlaying(e.target), true);

addEventListener('pagehide', () => {
  playing.clear();
  report();
});

addEventListener('pageshow', (event) => {
  // The back button can bring back a page from before a change.
  if (event.persisted) reloadIfChanged();
  for (const video of document.querySelectorAll('video')) if (!video.paused) onPlaying(video);
  report();
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === 'local' && (changes.noDrops || changes.noPoints)) reloadIfChanged();
});

chrome.runtime.onMessage.addListener((message, _sender, respond) => {
  if (message.type === 'state') respond(state());
});
