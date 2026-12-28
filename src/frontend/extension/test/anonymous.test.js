import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const source = readFileSync(new URL('../public/anonymous.js', import.meta.url), 'utf8');

const URL_GQL = 'https://gql.twitch.tv/gql';
const live = { operationName: 'PlaybackAccessToken', variables: { isLive: true, login: 'one' } };
const prefetch = { operationName: 'PrefetchPlaybackAccessToken', variables: { login: 'two', playerType: 'site' } };
const recording = { operationName: 'PlaybackAccessToken', variables: { isLive: false, vodID: '1' } };
const tracking = { query: 'mutation($i: SendSpadeEventsInput!) { sendSpadeEvents(input: $i) { statusCode } }' };
const other = { operationName: 'Other' };
const SENT = { data: { sendSpadeEvents: { statusCode: 204 } } };
const headers = { Authorization: 'OAuth secret', 'Client-Id': 'c', 'X-Device-Id': 'd', 'Content-Type': 'text/plain' };

function page(toggles) {
  const requests = [];
  const document = new EventTarget();
  const window = {
    fetch: async (url, init) => {
      const body = init?.body && JSON.parse(init.body);
      requests.push({ url, body, loggedIn: new Headers(init?.headers).has('Authorization'), init });
      const answer = (op) => ({ data: op.operationName });
      return Response.json(Array.isArray(body) ? body.map(answer) : answer(body ?? {}));
    },
  };
  vm.runInNewContext(source, { window, document, CustomEvent, Headers, Response, URL });
  const decide = (t) => document.dispatchEvent(new CustomEvent('autolurk-toggles', { detail: JSON.stringify(t) }));
  if (toggles) decide({ noDrops: false, noPoints: false, ...toggles });
  const gql = async (body) =>
    (await window.fetch(URL_GQL, { method: 'POST', headers, body: JSON.stringify(body) })).json();
  return { requests, window, decide, gql };
}

test('changes nothing without a toggle', async () => {
  const p = page({});
  for (const body of [live, tracking, [live, tracking, other]]) await p.gql(body);
  assert.deepEqual(p.requests.map((r) => r.loggedIn), [true, true, true]);
});

test('requests live video without the login', async () => {
  const p = page({ noDrops: true });
  assert.deepEqual(await p.gql(live), { data: 'PlaybackAccessToken' });
  await p.gql([{ ...live, operationName: 'PlaybackAccessToken_Template' }, prefetch]);
  for (const { init } of p.requests) {
    assert.deepEqual([...new Headers(init.headers).keys()], ['client-id', 'content-type']);
    assert.equal(init.credentials, 'omit');
  }
  await p.gql(recording);
  await p.gql(tracking);
  await p.gql(other);
  assert.deepEqual(p.requests.map((r) => r.loggedIn), [false, false, true, true, true]);
});

test('answers the tracking events itself', async () => {
  const p = page({ noPoints: true });
  assert.deepEqual(await p.gql(tracking), SENT);
  assert.deepEqual(await p.gql([tracking]), [SENT]);
  assert.equal(p.requests.length, 0);
  await p.gql(live);
  assert.equal(p.requests[0].loggedIn, true);
});

test('splits a batch and keeps the order of the answers', async () => {
  const p = page({ noDrops: true, noPoints: true });
  const answers = await p.gql([other, live, tracking, recording]);
  assert.deepEqual(answers, [{ data: 'Other' }, { data: 'PlaybackAccessToken' }, SENT, { data: 'PlaybackAccessToken' }]);
  assert.deepEqual(p.requests.map((r) => [r.loggedIn, r.body.length]), [[true, 2], [false, 1]]);
});

test('waits for the toggles, other requests do not', async () => {
  const p = page();
  const video = p.gql(live);
  await p.gql(other);
  await p.window.fetch('https://example.com/');
  assert.equal(p.requests.length, 2);
  p.decide({ noDrops: true, noPoints: false });
  await video;
  assert.equal(p.requests[2].loggedIn, false);
});
