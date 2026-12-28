import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const source = readFileSync(new URL('../public/content.js', import.meta.url), 'utf8');

class Video extends EventTarget {
  paused = true;
  duration = Infinity;
}

const OFF = { noDrops: false, noPoints: false };

const settled = () => new Promise((resolve) => setImmediate(resolve));

async function page(t, path, stored = {}) {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  const sent = [];
  const listeners = {};
  const toPage = [];
  let ask;
  let changed;
  let reloads = 0;
  const context = vm.createContext({
    location: { pathname: path, reload: () => reloads++ },
    CustomEvent,
    document: {
      cookie: 'a=b; login=SomeUser; twilight-user=secret',
      addEventListener: (type, f) => (listeners[type] = f),
      dispatchEvent: (e) => void toPage.push(JSON.parse(e.detail)),
      querySelectorAll: () => [],
    },
    addEventListener: (type, f) => (listeners[type] = f),
    HTMLVideoElement: Video,
    setTimeout,
    Date,
    chrome: {
      storage: {
        local: { get: async (defaults) => ({ ...defaults, ...stored }) },
        onChanged: { addListener: (f) => (changed = f) },
      },
      runtime: {
        sendMessage: async (m) => void sent.push(m),
        onMessage: { addListener: (f) => (ask = f) },
      },
    },
  });
  vm.runInContext(source, context);
  await settled();
  return {
    toPage,
    reloads: () => reloads,
    async change(values) {
      Object.assign(stored, values);
      changed(values, 'local');
      await settled();
    },
    context,
    sent,
    listeners,
    last: () => JSON.parse(JSON.stringify(sent.at(-1) ?? null)),
    state: () => {
      let answer;
      ask({ type: 'state' }, null, (s) => (answer = s));
      return JSON.parse(JSON.stringify(answer));
    },
    play(video) {
      video.paused = false;
      listeners.playing({ target: video });
    },
    stop(video, type = 'pause') {
      video.paused = true;
      video.dispatchEvent(new Event(type));
    },
  };
}

test('channel from the address', async (t) => {
  const { context } = await page(t, '/');
  const cases = {
    '/SomeChannel': 'somechannel',
    '/some_channel/': 'some_channel',
    '/popout/name/player': 'name',
    '/moderator/name': 'name',
    '/': null,
    '/directory': null,
    '/directory/following': null,
    '/videos/123': null,
    '/name/videos': null,
    '/popout/name/chat': null,
  };
  for (const [path, want] of Object.entries(cases)) assert.equal(context.channelOf(path), want, path);
});

test('reports a stream after ten seconds and its end at once', async (t) => {
  const p = await page(t, '/one');
  const video = new Video();
  p.play(video);
  assert.deepEqual(p.last(), { type: 'playing', login: 'someuser', channels: [], starting: ['one'], ...OFF });
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.last(), { type: 'playing', login: 'someuser', channels: ['one'], starting: [], ...OFF });
  p.stop(video);
  assert.deepEqual(p.last().channels, []);
});

test('the mini-player keeps its channel, also after a pause', async (t) => {
  const p = await page(t, '/one');
  const video = new Video();
  p.play(video);
  t.mock.timers.tick(10_100);
  p.context.location.pathname = '/directory';
  assert.deepEqual(p.state().channels, ['one']);
  p.stop(video);
  p.play(video);
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.last().channels, ['one']);
});

test('the same player changes the channel', async (t) => {
  const p = await page(t, '/one');
  const video = new Video();
  p.play(video);
  t.mock.timers.tick(10_100);
  p.context.location.pathname = '/two';
  p.stop(video, 'emptied');
  p.play(video);
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.last().channels, ['two']);
});

test('ignores previews and recordings', async (t) => {
  const p = await page(t, '/directory');
  p.play(new Video());
  t.mock.timers.tick(10_100);
  assert.equal(p.last(), null);
  p.context.location.pathname = '/one';
  const recording = new Video();
  recording.duration = 3600;
  p.play(recording);
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.state(), { login: 'someuser', channels: [], starting: [], ...OFF });
});

test('leaving the page ends the stream', async (t) => {
  const p = await page(t, '/one');
  p.play(new Video());
  t.mock.timers.tick(10_100);
  p.listeners.pagehide();
  assert.deepEqual(p.last().channels, []);
});

test('passes the toggles on and reloads the page when they change', async (t) => {
  const p = await page(t, '/one', { noDrops: true });
  assert.deepEqual(p.toPage, [{ noDrops: true, noPoints: false }]);
  p.listeners['autolurk-ready']();
  assert.equal(p.toPage.length, 2);
  assert.equal(p.state().noDrops, true);
  await p.change({ login: 'me' });
  await p.change({ noDrops: true });
  p.listeners.pageshow({ persisted: true });
  await settled();
  assert.equal(p.reloads(), 0);
  await p.change({ noPoints: true });
  assert.equal(p.reloads(), 1);
  p.listeners.pageshow({ persisted: true });
  await settled();
  assert.equal(p.reloads(), 2);
});
