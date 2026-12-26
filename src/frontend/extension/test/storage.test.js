import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseServer, permissionFor } from '../storage.ts';

test('server address', () => {
  const cases = {
    'rack:8090': 'http://rack:8090',
    ' http://192.168.1.10:8080/#a/status ': 'http://192.168.1.10:8080',
    'https://autolurk.example.com': 'https://autolurk.example.com',
    'ftp://rack': null,
    'not an address': null,
    'http://not%20valid': null,
    '': null,
  };
  for (const [input, want] of Object.entries(cases)) assert.equal(parseServer(input), want, input);
});

test('permission without the port', () => {
  assert.equal(permissionFor('http://rack:8090'), 'http://rack/*');
});
