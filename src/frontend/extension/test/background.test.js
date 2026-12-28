import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const source = readFileSync(new URL('../public/background.js', import.meta.url), 'utf8');

const area = (data) => ({
  data,
  get: async (keys) => {
    const names = typeof keys === 'string' ? [keys] : Object.keys(keys);
    const defaults = typeof keys === 'string' ? {} : keys;
    return structuredClone(Object.fromEntries(names.map((k) => [k, data[k] ?? defaults[k]])));
  },
  set: async (values) => void Object.assign(data, JSON.parse(JSON.stringify(values))),
});

/** Every event starts the script again, as the browser may stop it in between. */
function browser(local = { server: 'http://server:8080', client: 'c' }) {
  const b = { requests: [], alarm: false, badge: '', icon: 'icons/16.png', accounts: ['me'], answers: {}, status: 200, now: 1_000_000 };
  const storage = { local: area(local), session: area({}) };
  const run = () => {
    const on = {};
    const event = (name) => ({ addListener: (f) => (on[name] = f) });
    const context = vm.createContext({
      console,
      setTimeout: (f, ms, v) => setTimeout(f, ms / 1000, v),
      AbortSignal,
      crypto: { randomUUID: () => 'new' },
      Date: { now: () => b.now },
      fetch: async (url, init) => {
        if (b.status === 0) throw new TypeError('failed');
        assert.equal(init.credentials, 'omit');
        b.authorization = init.headers.Authorization;
        b.requests.push({ url, ...JSON.parse(init.body) });
        return { status: b.status, ok: b.status === 200, json: async () => ({ accounts: b.accounts }) };
      },
      chrome: {
        storage,
        action: { setBadgeText: async ({ text }) => void (b.badge = text), setIcon: async ({ path }) => void (b.icon = path[16]) },
        alarms: { create: async () => void (b.alarm = true), clear: async () => void (b.alarm = false), onAlarm: event('alarm') },
        tabs: {
          sendMessage: async (id) => {
            if (!(id in b.answers)) throw new Error('no receiver');
            return b.answers[id];
          },
          onRemoved: event('removed'),
        },
        runtime: { onMessage: event('message') },
      },
    });
    vm.runInContext(source, context);
    return on;
  };
  b.local = local;
  b.playing = (tab, channels, { login = 'me', starting = [], ...toggles } = {}) =>
    new Promise((done) => run().message({ type: 'playing', login, channels, starting, ...toggles }, { tab: { id: tab } }, done));
  b.sync = () => new Promise((done) => run().message({ type: 'sync' }, {}, done));
  b.close = (tab) => run().removed(tab);
  b.tick = () => run().alarm({ name: 'report' });
  b.last = () => b.requests.at(-1)?.watching;
  return b;
}

test('sends the list on changes only', async () => {
  const b = browser();
  await b.playing(1, ['one']);
  assert.deepEqual(b.requests, [
    { url: 'http://server:8080/api/watching', client: 'c', watching: [{ account: 'me', channels: ['one'] }] },
  ]);
  assert.equal(b.alarm, true);
  await b.playing(1, ['one']);
  await b.playing(2, ['one']);
  assert.equal(b.requests.length, 1);
  await b.playing(2, ['two']);
  assert.deepEqual(b.last(), [{ account: 'me', channels: ['one', 'two'] }]);
  await b.close(1);
  assert.deepEqual(b.last(), [{ account: 'me', channels: ['two'] }]);
  await b.close(2);
  assert.deepEqual(b.last(), []);
  assert.equal(b.alarm, false);
});

test('keeps accounts apart and ignores tabs without a login', async () => {
  const b = browser();
  await b.playing(1, ['one'], { login: null });
  assert.equal(b.requests.length, 0);
  await b.playing(1, ['one']);
  await b.playing(2, ['two'], { login: 'other' });
  assert.deepEqual(b.last(), [
    { account: 'me', channels: ['one'] },
    { account: 'other', channels: ['two'] },
  ]);
  assert.equal(b.local.login, 'other');
});

test('a reload continues the channel at once, a new channel waits', async () => {
  const b = browser();
  await b.playing(1, [], { starting: ['one'] });
  assert.equal(b.requests.length, 0);
  await b.playing(1, ['one']);
  await b.playing(1, []);
  b.now += 4000;
  await b.playing(1, [], { starting: ['one'] });
  assert.deepEqual(b.last(), [{ account: 'me', channels: ['one'] }]);
  await b.playing(1, []);
  b.now += 30_000;
  await b.playing(1, [], { starting: ['one'] });
  assert.deepEqual(b.last(), []);
});

test('repeats the list and drops tabs that no longer answer', async () => {
  const b = browser();
  await b.playing(1, ['one']);
  await b.playing(2, ['two']);
  b.answers = { 1: { login: 'me', channels: ['one'], starting: [] } };
  await b.tick();
  assert.deepEqual(b.last(), [{ account: 'me', channels: ['one'] }]);
  await b.tick();
  assert.equal(b.requests.length, 4);
  b.answers = {};
  await b.tick();
  assert.deepEqual(b.last(), []);
  assert.equal(b.alarm, false);
});

test('shows when the server is not reachable', async () => {
  const b = browser();
  b.status = 0;
  await b.playing(1, ['one']);
  assert.equal(b.badge, '!');
  b.status = 200;
  assert.equal(await b.sync(), 200);
  assert.equal(b.badge, '');
});

test('sends the login and shows when it is refused', async () => {
  const b = browser();
  await b.playing(1, ['one']);
  assert.equal(b.authorization, undefined);
  b.local.token = 'secret';
  b.status = 401;
  assert.equal(await b.sync(), 401);
  assert.equal(b.authorization, 'Bearer secret');
  assert.equal(b.badge, '!');
  assert.equal(b.icon, 'icons/16.png');
  b.status = 200;
  await b.sync();
  assert.equal(b.badge, '');
});

test('the icon shows when a stream is reported', async () => {
  const b = browser();
  await b.playing(1, ['one']);
  await b.playing(2, ['two']);
  await b.close(1);
  assert.equal(b.icon, 'icons/16-watching.png');
  await b.close(2);
  assert.equal(b.icon, 'icons/16.png');
  await b.playing(1, ['one']);
  b.status = 0;
  b.answers = { 1: { login: 'me', channels: ['one'], starting: [] } };
  await b.tick();
  assert.equal(b.icon, 'icons/16.png');
  b.status = 200;
  await b.tick();
  assert.equal(b.icon, 'icons/16-watching.png');
  b.accounts = [];
  await b.tick();
  assert.equal(b.icon, 'icons/16.png');
});

test('sends nothing without a server address', async () => {
  const b = browser({});
  await b.playing(1, ['one']);
  assert.equal(b.requests.length, 0);
  assert.equal(b.badge, '');
});

test('reports streams with one toggle, but not with both', async () => {
  const b = browser();
  const both = { noDrops: true, noPoints: true };
  await b.playing(1, ['one'], both);
  assert.equal(b.requests.length, 0);
  assert.equal(b.icon, 'icons/16-anonymous.png');
  assert.equal(b.alarm, true);
  b.answers = { 1: { login: 'me', channels: ['one'], starting: [], ...both } };
  await b.tick();
  assert.equal(b.icon, 'icons/16-anonymous.png');
  await b.playing(2, ['two'], { noDrops: true });
  assert.deepEqual(b.last(), [{ account: 'me', channels: ['two'], noDrops: true }]);
  await b.playing(2, ['two'], { noPoints: true });
  assert.deepEqual(b.last(), [{ account: 'me', channels: ['two'], noPoints: true }]);
  await b.close(2);
  assert.deepEqual(b.last(), []);
  assert.equal(b.icon, 'icons/16-anonymous.png');
  await b.close(1);
  assert.equal(b.icon, 'icons/16.png');
  assert.equal(b.alarm, false);
});
