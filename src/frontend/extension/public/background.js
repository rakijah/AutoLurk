// Collects what the Twitch tabs play and sends the full list to the AutoLurk server.

const ALARM = 'report';
const REQUEST_TIMEOUT = 10_000;
const TAB_TIMEOUT = 5_000;
// A channel that plays again this soon, such as after a page reload, never ended.
const RELOAD_TIME = 20_000;
// Limits of the server.
const MAX_ACCOUNTS = 20;
const MAX_CHANNELS = 10;

// The browser stops this script when it's idle, so the state is kept in the session storage.
const readState = () => chrome.storage.session.get({ tabs: {}, ended: {}, open: false });

const icon = (suffix) => ({ 16: `icons/16${suffix}.png`, 48: `icons/48${suffix}.png` });
const ICON = icon('');
const WATCHING_ICON = icon('-watching');
const ANONYMOUS_ICON = icon('-anonymous');

let queue = Promise.resolve();

/** Runs one change of the state after the other. */
function exclusive(change) {
  const run = async () => {
    try {
      return await change();
    } catch (e) {
      console.error(e);
    }
  };
  return (queue = queue.then(run));
}

function applyTab(state, id, report) {
  const before = state.tabs[id]?.channels ?? [];
  const now = Date.now();
  for (const [channel, at] of Object.entries(state.ended)) if (now - at > RELOAD_TIME) delete state.ended[channel];
  const channels = report?.login
    ? [...report.channels, ...report.starting.filter((c) => state.ended[c] || before.includes(c))]
    : [];
  for (const channel of before) if (!channels.includes(channel)) state.ended[channel] = now;
  if (channels.length > 0) {
    state.tabs[id] = { login: report.login, channels, noDrops: !!report.noDrops, noPoints: !!report.noPoints };
  } else {
    delete state.tabs[id];
  }
}

function watching(tabs) {
  const entries = new Map();
  for (const { login, channels, noDrops, noPoints } of Object.values(tabs)) {
    // Doesn't count for the account at all.
    if (noDrops && noPoints) continue;
    const key = JSON.stringify([login, noDrops, noPoints]);
    const entry = entries.get(key) ?? {
      account: login,
      channels: [],
      ...(noDrops && { noDrops }),
      ...(noPoints && { noPoints }),
    };
    entry.channels = [...new Set([...entry.channels, ...channels])].slice(0, MAX_CHANNELS);
    entries.set(key, entry);
  }
  return [...entries.values()].slice(0, MAX_ACCOUNTS);
}

const isAnonymous = (tabs) => Object.values(tabs).some((t) => t.noDrops || t.noPoints);

async function clientId() {
  const { client } = await chrome.storage.local.get('client');
  if (client) return client;
  const created = crypto.randomUUID();
  await chrome.storage.local.set({ client: created });
  return created;
}

/** Sends the list. The status is 0 if there was no answer. */
async function send(list) {
  const { server, token } = await chrome.storage.local.get({ server: '', token: '' });
  if (!server) return { status: null, reported: false };
  let status = 0;
  let reported = false;
  try {
    const response = await fetch(`${server}/api/watching`, {
      method: 'PUT',
      // The login cookie of the web interface isn't meant for the extension.
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', ...(token && { Authorization: `Bearer ${token}` }) },
      body: JSON.stringify({ client: await clientId(), watching: list }),
      signal: AbortSignal.timeout(REQUEST_TIMEOUT),
    });
    status = response.status;
    // The server names the accounts it knows.
    reported = list.length > 0 && response.ok && (await response.json()).accounts.length > 0;
  } catch {
    // Shown by the badge.
  }
  await chrome.action.setBadgeText({ text: status === 0 || status === 401 ? '!' : '' });
  return { status, reported };
}

async function sync(state, force = false) {
  const list = watching(state.tabs);
  const open = list.length > 0;
  const changed = open || state.open || force;
  await chrome.storage.session.set({ ...state, open });
  if (Object.keys(state.tabs).length > 0) await chrome.alarms.create(ALARM, { periodInMinutes: 0.5 });
  else await chrome.alarms.clear(ALARM);
  const { status, reported } = changed ? await send(list) : { status: null, reported: false };
  await chrome.action.setIcon({ path: isAnonymous(state.tabs) ? ANONYMOUS_ICON : reported ? WATCHING_ICON : ICON });
  return status;
}

async function updateTab(id, report) {
  const state = await readState();
  const summary = () => JSON.stringify([watching(state.tabs), isAnonymous(state.tabs)]);
  const before = summary();
  applyTab(state, id, report);
  if (summary() === before) await chrome.storage.session.set(state);
  else await sync(state);
}

async function askTab(id) {
  const timeout = new Promise((resolve) => setTimeout(resolve, TAB_TIMEOUT, null));
  try {
    return await Promise.race([chrome.tabs.sendMessage(id, { type: 'state' }), timeout]);
  } catch {
    return null;
  }
}

async function checkTabs() {
  const state = await readState();
  const ids = Object.keys(state.tabs).map(Number);
  const reports = await Promise.all(ids.map(askTab));
  ids.forEach((id, i) => applyTab(state, id, reports[i]));
  await sync(state);
}

chrome.runtime.onMessage.addListener((message, sender, respond) => {
  (async () => {
    if (message.type === 'playing' && sender.tab) {
      if (message.login) await chrome.storage.local.set({ login: message.login });
      await exclusive(() => updateTab(sender.tab.id, message));
      respond();
    } else if (message.type === 'sync') {
      respond(await exclusive(async () => sync(await readState(), true)));
    } else {
      respond();
    }
  })();
  return true;
});

chrome.tabs.onRemoved.addListener((id) => exclusive(() => updateTab(id, null)));

chrome.alarms.onAlarm.addListener(() => exclusive(checkTabs));
