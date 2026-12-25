import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const source = readFileSync(new URL('../public/content.js', import.meta.url), 'utf8');

class Video extends EventTarget {
  paused = true;
  duration = Infinity;
}

function page(t, path) {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  const sent = [];
  const listeners = {};
  let ask;
  const context = vm.createContext({
    location: { pathname: path },
    document: {
      cookie: 'a=b; login=SomeUser; twilight-user=secret',
      addEventListener: (type, f) => (listeners[type] = f),
      querySelectorAll: () => [],
    },
    addEventListener: (type, f) => (listeners[type] = f),
    HTMLVideoElement: Video,
    setTimeout,
    Date,
    chrome: {
      runtime: {
        sendMessage: async (m) => void sent.push(m),
        onMessage: { addListener: (f) => (ask = f) },
      },
    },
  });
  vm.runInContext(source, context);
  return {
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

test('channel from the address', (t) => {
  const { context } = page(t, '/');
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

test('reports a stream after ten seconds and its end at once', (t) => {
  const p = page(t, '/one');
  const video = new Video();
  p.play(video);
  assert.deepEqual(p.last(), { type: 'playing', login: 'someuser', channels: [], starting: ['one'] });
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.last(), { type: 'playing', login: 'someuser', channels: ['one'], starting: [] });
  p.stop(video);
  assert.deepEqual(p.last().channels, []);
});

test('the mini-player keeps its channel, also after a pause', (t) => {
  const p = page(t, '/one');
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

test('the same player changes the channel', (t) => {
  const p = page(t, '/one');
  const video = new Video();
  p.play(video);
  t.mock.timers.tick(10_100);
  p.context.location.pathname = '/two';
  p.stop(video, 'emptied');
  p.play(video);
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.last().channels, ['two']);
});

test('ignores previews and recordings', (t) => {
  const p = page(t, '/directory');
  p.play(new Video());
  t.mock.timers.tick(10_100);
  assert.equal(p.last(), null);
  p.context.location.pathname = '/one';
  const recording = new Video();
  recording.duration = 3600;
  p.play(recording);
  t.mock.timers.tick(10_100);
  assert.deepEqual(p.state(), { login: 'someuser', channels: [], starting: [] });
});

test('leaving the page ends the stream', (t) => {
  const p = page(t, '/one');
  p.play(new Video());
  t.mock.timers.tick(10_100);
  p.listeners.pagehide();
  assert.deepEqual(p.last().channels, []);
});
