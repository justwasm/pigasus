// Framework-independent protocol and serial polling primitives, tested with node:test.
export const VIEWS = ['summary', 'prompt', 'wire', 'logs', 'trajectory', 'requests', 'context'];
export const API = '/__agy/api/diagnostics/v1/';

// An explicit null payload is evidence of absence, never a fallback to the envelope.
export function payload(value) {
  if (value && Object.hasOwn(value, 'data')) return value.data;
  return value?.schemaVersion ? null : value;
}
export function rowsOf(value, view) {
  const p = payload(value);
  if (Array.isArray(p)) return p;
  for (const key of ['items', view, 'records', 'steps', 'entries']) {
    if (Array.isArray(p?.[key])) return p[key];
  }
  return [];
}
export function readSelection(url) {
  const p = new URL(url).searchParams;
  return { conversation: p.get('conversation') || '', view: VIEWS.includes(p.get('view')) ? p.get('view') : 'summary' };
}
export function viewURL(url, conversation, view) {
  const u = new URL(url);
  u.searchParams.delete('token'); u.hash = '';
  u.searchParams.set('view', view);
  if (conversation) u.searchParams.set('conversation', conversation); else u.searchParams.delete('conversation');
  return u.pathname + u.search;
}
export function availabilityOf(value) {
  const a = value?.availability;
  if (typeof a === 'string') return { status: a, reason: value?.reason };
  return { status: a?.status || (a?.available === true ? 'available' : a?.available === false ? 'unavailable' : 'unknown'), reason: a?.reason || value?.reason };
}
export class DiagnosticsError extends Error {
  constructor(message, status, evidence) { super(message); this.status = status; this.evidence = evidence; }
}
export async function requestJSON(path, { token = '', signal, fetcher = fetch } = {}) {
  const response = await fetcher(API + path, { signal, cache: 'no-store', credentials: 'same-origin', redirect: 'error', headers: token ? { 'x-codeium-csrf-token': token } : {} });
  const isJSON = (response.headers.get('content-type') || '').includes('application/json');
  const evidence = isJSON ? await response.json() : null;
  if (!response.ok) {
    const reason = availabilityOf(evidence).reason;
    const message = response.status === 401 || response.status === 403
      ? 'Authorization required. Reopen diagnostics with your server token.'
      : reason || (response.status === 404 ? 'The requested evidence was not found or is no longer retained.' : `Request failed (HTTP ${response.status}).`);
    throw new DiagnosticsError(message, response.status, evidence);
  }
  if (!isJSON) throw new DiagnosticsError('Diagnostics backend unavailable: expected JSON.', response.status);
  return evidence;
}
// Never start another cycle until every promise in the current cycle settles.
// The owner stops this loop on hidden/pause/navigation and ignores its aborted responses.
export function serialPoll(task, { interval = 2000, maximum = 30000, onError = () => {}, schedule = setTimeout, cancel = clearTimeout } = {}) {
  const controller = new AbortController();
  let timer, failures = 0;
  async function tick() {
    try { await task(controller.signal); failures = 0; }
    catch (error) { if (!controller.signal.aborted) { failures++; onError(error, failures); } }
    finally { if (!controller.signal.aborted) timer = schedule(tick, Math.min(maximum, interval * 2 ** Math.min(failures, 8))); }
  }
  void tick();
  return () => { controller.abort(); cancel(timer); };
}
