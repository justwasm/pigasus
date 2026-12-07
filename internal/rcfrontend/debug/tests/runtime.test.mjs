import test from 'node:test';
import assert from 'node:assert/strict';
import { payload, rowsOf, readSelection, viewURL, availabilityOf, requestJSON, serialPoll } from '../assets/runtime.mjs';
const settle = () => new Promise(resolve => setImmediate(resolve));
test('missing facts and explicit null do not become zero or the envelope', () => {
  assert.equal(payload({ data: null, scope: 'process' }), null);
  assert.equal(payload({ schemaVersion: '1', availability: { status: 'unavailable' } }), null);
  assert.deepEqual(rowsOf({ data: { items: null } }, 'requests'), []);
  assert.equal(availabilityOf({}).status, 'unknown');
  assert.equal(availabilityOf({ availability: { available: false } }).status, 'unavailable');
});
test('invalid conversation is retained and links remove startup credentials', () => {
  const url = 'http://localhost/debug/?token=secret&conversation=missing&view=requests#token';
  assert.deepEqual(readSelection(url), { conversation: 'missing', view: 'requests' });
  assert.equal(viewURL(url, 'missing', 'context'), '/debug/?conversation=missing&view=context');
  assert.deepEqual(readSelection('http://localhost/debug/?view=invalid'), { conversation: '', view: 'summary' });
});
test('transport sends credentials only in a same-origin header and preserves unavailable reason', async () => {
  let called;
  await assert.rejects(requestJSON('snapshot?conversation=missing', { token: 'secret', fetcher: async (...args) => {
    called = args;
    return new Response(JSON.stringify({ availability: { status: 'unavailable', reason: 'Conversation was not found.' } }), { status: 404, headers: { 'content-type': 'application/json' } });
  } }), error => error.status === 404 && error.message === 'Conversation was not found.' && error.evidence.availability.status === 'unavailable');
  assert.equal(called[0], '/__agy/api/diagnostics/v1/snapshot?conversation=missing');
  assert.equal(called[1].headers['x-codeium-csrf-token'], 'secret');
  assert.equal(called[1].cache, 'no-store');
  assert.equal(called[1].redirect, 'error');
});
test('HTML fallback cannot masquerade as successful diagnostics', async () => {
  await assert.rejects(requestJSON('capabilities', { fetcher: async () => new Response('<html>chat</html>', { headers: { 'content-type': 'text/html' } }) }), /expected JSON/);
});
test('serial polling waits for settlement and aborts without scheduling another request', async () => {
  let release, signal, count = 0;
  const timers = [];
  const stop = serialPoll(async s => { signal = s; count++; await new Promise(r => { release = r; }); }, { schedule: (fn, delay) => { timers.push({ fn, delay }); return 1; }, cancel: () => {} });
  await settle();
  assert.equal(count, 1); assert.equal(timers.length, 0);
  stop(); assert.equal(signal.aborted, true); release(); await settle();
  assert.equal(timers.length, 0); assert.equal(count, 1);
});
test('polling backs off after failure, caps delay, and recovers after success', async () => {
  const timers = [], errors = []; let fail = true;
  const stop = serialPoll(async () => { if (fail) throw Error('offline'); }, { interval: 2, maximum: 8, schedule: (fn, delay) => { timers.push({ fn, delay }); return 1; }, cancel: () => {}, onError: e => errors.push(e.message) });
  await settle(); assert.equal(timers.at(-1).delay, 4);
  await timers.at(-1).fn(); assert.equal(timers.at(-1).delay, 8);
  await timers.at(-1).fn(); assert.equal(timers.at(-1).delay, 8);
  fail = false; await timers.at(-1).fn(); assert.equal(timers.at(-1).delay, 2);
  stop(); assert.equal(errors.length, 3);
});
