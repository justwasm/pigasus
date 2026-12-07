import { h, render } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import htm from 'htm';
import { VIEWS, payload, rowsOf, readSelection, viewURL as makeViewURL, availabilityOf, requestJSON, serialPoll } from './runtime.mjs';
const html = htm.bind(h);
const tokenNode = document.querySelector('meta[name="debug-token"]');
const token = tokenNode?.content || new URL(location.href).searchParams.get('token') || '';
tokenNode?.remove();
const cleanURL = new URL(location.href);
cleanURL.searchParams.delete('token');
cleanURL.hash = '';
history.replaceState(null, '', cleanURL);

/** Read only supported view names while preserving explicit conversation selection. */
function selection() {
  return readSelection(location.href);
}
/** Fetch authenticated JSON without caching, redirects, or credentials in URLs. */
async function api(path, signal) {
  return requestJSON(path, { token, signal });
}
/** Format diagnostic evidence without treating missing facts as zero. */
function text(value) {
  if (value === null || value === undefined || value === '') return 'Unavailable';
  if (typeof value === 'object') return JSON.stringify(value, null, 2);
  return String(value);
}
/** Humanize DTO field names for compact evidence cards. */
function label(key) { return key.replace(/([a-z])([A-Z])/g, '$1 $2').replaceAll('_', ' ').replace(/^./, c => c.toUpperCase()); }
/** Preserve unavailable versus transport errors in every view. */
function Availability({ value }) {
  if (!value) return null;
  const { status, reason } = availabilityOf(value);
  if (status === 'available') return null;
  return html`<p class="notice">${label(status)}: ${reason || 'Availability has not been reported by this backend.'}</p>`;
}
/** Render scalar facts as semantic definitions and structured facts as disclosures. */
function Facts({ value }) {
  if (value === undefined || value === null) return html`<p class="muted">No captured evidence.</p>`;
  if (typeof value !== 'object') return html`<pre>${text(value)}</pre>`;
  return html`<div class="facts">${Object.entries(value).filter(([key]) => !['schemaVersion', 'generatedAt', 'revision', 'availability'].includes(key)).map(([key, item]) => typeof item === 'object' && item !== null
    ? html`<details key=${key}><summary>${label(key)} ${Array.isArray(item) ? `(${item.length})` : ''}</summary><pre>${text(item)}</pre></details>`
    : html`<dl key=${key}><dt>${label(key)}</dt><dd>${text(item)}</dd></dl>`)}</div>`;
}
/** Build a same-origin, credential-free deep link for history and navigation. */
function viewURL(conversation, view) {
  return makeViewURL(location.href, conversation, view);
}
/** Display an explicitly requested, frozen body as text; never inject HTML. */
function BodyReader({ resource, conversation, close }) {
  const [state, setState] = useState({ loading: true });
  const [format, setFormat] = useState('raw');
  const [side, setSide] = useState('requestBody');
  const [copied, setCopied] = useState('');
  const readerHeading = useRef(null);
  useEffect(() => {
    const trigger = document.activeElement;
    readerHeading.current?.focus();
    return () => { if (trigger?.isConnected) trigger.focus({ preventScroll: true }); };
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    setState({ loading: true }); setCopied(''); setFormat('raw');
    api(resource.path, controller.signal).then(data => { if (!controller.signal.aborted) setState({ data }); }).catch(error => { if (!controller.signal.aborted) setState({ error: error.message }); });
    return () => controller.abort();
  }, [resource.path, conversation]);
  const p = payload(state.data);
  const selectedBody = p && Object.hasOwn(p, 'requestBody') ? p[side] : p;
  const raw = typeof selectedBody === 'string' ? selectedBody : (selectedBody?.text ?? selectedBody?.content ?? selectedBody?.body ?? selectedBody);
  const rawText = typeof raw === 'string' ? raw : raw == null ? '' : JSON.stringify(raw, null, 2);
  let display = rawText, parseError = '';
  if (format === 'json' && rawText) {
    try { display = JSON.stringify(JSON.parse(rawText), null, 2); }
    catch { parseError = 'This body is not JSON. Showing the original text.'; }
  }
  /** Copy only the evidence currently visible, reporting browser permission failures. */
  async function copy() {
    try { await navigator.clipboard.writeText(display); setCopied('Copied.'); }
    catch { setCopied('Copy failed. Select the text and copy it manually.'); }
  }
  return html`<section class="reader" aria-labelledby="reader-heading"><div class="section-head"><h2 id="reader-heading" ref=${readerHeading} tabIndex="-1">${resource.title}</h2><button onClick=${close}>Close reader</button></div>
    <p class="muted">Captured evidence · frozen while reading. Bodies may contain secrets or private file content.</p>
    <div class="reader-controls">${p && Object.hasOwn(p, 'requestBody') && html`<label for="reader-side">Saved side<select id="reader-side" value=${side} onChange=${e => { setSide(e.currentTarget.value); setCopied(''); }}><option value="requestBody">Request body</option><option value="responseBody">Response body</option></select></label>`}<label for="reader-format">Format <select id="reader-format" value=${format} onChange=${e => setFormat(e.currentTarget.value)}><option value="raw">Raw text</option><option value="json">JSON pretty</option></select></label><button onClick=${copy} disabled=${!rawText}>Copy text</button><span role="status">${copied}</span></div>
    ${state.loading && html`<p>Loading body…</p>`}${state.error && html`<p role="alert" class="error">${state.error}</p>`}
    <${Availability} value=${state.data}/>${parseError && html`<p class="notice">${parseError}</p>`}${format === 'json' && !parseError && rawText && html`<p class="muted">JSON pretty may normalize numbers and key order. Use Raw text for exact retained evidence.</p>`}
    ${(p?.truncated || p?.requestTruncated || p?.responseTruncated || p?.requestBodyTruncated || p?.responseBodyTruncated || selectedBody?.truncated) && html`<p class="notice">Truncated: only the retained portion is available.</p>`}
    ${state.data && html`<pre class="body-text" tabIndex="0">${display}</pre>`}
    ${p && typeof p === 'object' && html`<details><summary>Body metadata and saved request/response</summary><pre>${text(p)}</pre></details>`}
  </section>`;
}
/** Render bounded lists with native table semantics and explicit lazy-body actions. */
function EvidenceList({ value, view, filter, openBody, conversation }) {
  const rows = rowsOf(value, view);
  const list = Array.isArray(rows) ? rows.filter(row => text(row).toLowerCase().includes(filter.toLowerCase())) : [];
  return html`<div class="table-wrapper" tabIndex="0" role="region" aria-label=${`${label(view)} evidence table`}><table><caption>${label(view)} · ${list.length} retained entries in this page</caption><thead><tr><th scope="col">Record</th><th scope="col">Evidence</th><th scope="col">Details</th></tr></thead><tbody>
    ${list.map((row, i) => {
      const id = row.id ?? row.requestId ?? row.index ?? i;
      const requestID = row.id ?? row.requestId;
      const bodyID = row.bodyId ?? row.body?.id ?? row.bodyRef?.id;
      const path = view === 'requests' && requestID != null ? `requests/${encodeURIComponent(requestID)}` : bodyID ? `body?${view === 'logs' ? 'scope=process' : `conversation=${encodeURIComponent(conversation)}`}&id=${encodeURIComponent(bodyID)}` : null;
      return html`<tr key=${id}><th scope="row">${text(row.title ?? row.type ?? row.method ?? row.level ?? id)}</th><td><details><summary>${text(row.summary ?? row.message ?? row.url ?? row.status ?? row.name ?? 'Captured metadata')}</summary><pre>${text(row)}</pre></details></td><td>${path ? html`<button onClick=${() => openBody({ title: `${label(view)} ${id}`, path })}>Read saved ${view === 'requests' ? 'request' : 'body'}</button>` : html`<span class="muted">No saved body</span>`}</td></tr>`;
    })}
    ${list.length === 0 && html`<tr><td colSpan="3">${filter ? 'No matching entries in this page.' : 'No retained entries.'}</td></tr>`}
  </tbody></table></div>`;
}
/** Walk prompt metadata lazily; only resource IDs are sent to the body endpoint. */
function PromptTree({ value, conversation, openBody }) {
  const p = payload(value);
  /** Render bounded DTO nodes as native disclosures with stable identity. */
  function node(item, key) {
    if (!item || typeof item !== 'object') return html`<p key=${key}>${text(item)}</p>`;
    const bodyID = item.bodyId ?? item.bodyRef?.id;
    return html`<details key=${key}><summary>${text(item.title ?? item.name ?? item.role ?? label(String(key)))}</summary>
      <${Facts} value=${Object.fromEntries(Object.entries(item).filter(([k]) => !['children', 'sections', 'tools', 'history'].includes(k)))}/>
      ${bodyID && html`<button onClick=${() => openBody({ title: text(item.title ?? item.name ?? key), path: `body?conversation=${encodeURIComponent(conversation)}&id=${encodeURIComponent(bodyID)}` })}>Read saved body</button>`}
      ${['children', 'sections', 'tools', 'history'].map(k => Array.isArray(item[k]) ? item[k].map((n, i) => node(n, `${k} ${i + 1}`)) : null)}
    </details>`;
  }
  return html`<div class="prompt-tree">${p && typeof p === 'object' ? Object.entries(p).map(([key, item]) => Array.isArray(item) ? html`<section key=${key}><h3>${label(key)} (${item.length})</h3>${item.map((n, i) => node(n, i + 1))}</section>` : node({ name: label(key), value: item }, key)) : html`<p>No captured prompt.</p>`}</div>`;
}
/** Render one conversation's model calls as a collapsible, ordered tree. */
function WireHistory({ value, conversation, openBody }) {
  const p = payload(value);
  const items = Array.isArray(p?.items) ? p.items : [];
  if (!items.length) return html`<p class="muted">No captured model calls for this conversation.</p>`;
  const verdict = c => (c?.cachePrefix === 'reusable' ? 'reusable' : c?.cachePrefix === 'broken' ? 'broken' : 'first call');
  /** Detail rows for one call, with a link to the retained text of each part. */
  function callNode(call, i) {
    const c = call.change;
    const part = (name, id, meta) => html`<details key=${id}><summary>${name} ${meta?.bytes != null ? `· ${meta.bytes} bytes` : ''}${meta?.truncated ? ' · truncated' : ''}</summary>
      <p class="muted">digest ${text(meta?.digest)}</p>
      <button onClick=${() => openBody({ title: `${name} · call ${call.index}`, path: `body?conversation=${encodeURIComponent(conversation)}&id=${encodeURIComponent(id)}` })}>Read saved body</button></details>`;
    return html`<details key=${i} open=${i === items.length - 1}>
      <summary>Call ${call.index + 1} · ${text(call.kind)} · ${call.invocation} messages · ${text(call.model)}${c ? ` · cache ${verdict(c)}` : ''}</summary>
      <${Facts} value=${{ kind: call.kind, model: call.model, at: call.at, invocation: call.invocation, truncated: call.truncated }}/>
      ${c && html`<div class="facts"><dl><dt>Prompt cache prefix</dt><dd>${verdict(c)} — ${text(c.reason)}</dd></dl>
        <dl><dt>Reusable prefix</dt><dd>${text(c.reusablePrefixMessages)} of ${text(c.prevMessages)} previous messages</dd></dl>
        <dl><dt>Append only</dt><dd>${text(c.appendOnly)}</dd></dl>
        <dl><dt>System prompt changed</dt><dd>${text(c.systemChanged)}</dd></dl>
        <dl><dt>Tool declarations changed</dt><dd>${text(c.toolsChanged)}</dd></dl>
        ${c.firstDivergentMessage != null && html`<dl><dt>First divergent message</dt><dd>#${c.firstDivergentMessage}</dd></dl>`}</div>`}
      <h4>Prologue</h4>
      ${part('System prompt', `w-${call.index}-sys`, call.system)}
      ${part('Tool declarations', `w-${call.index}-tools`, call.tools)}
      <h4>Messages (${call.invocation})</h4>
      ${(call.messages ?? []).map(m => part(`#${m.index} ${m.role}`, `w-${call.index}-${m.index}`, m))}
    </details>`;
  }
  return html`<div class="prompt-tree">
    <div class="facts">
      <dl><dt>Conversation turns</dt><dd>${text(p.turns)}</dd></dl>
      <dl><dt>Retained model calls</dt><dd>${text(p.retainedCalls)} of ${text(p.total)}</dd></dl>
    </div>
    <p class="notice">Each call is the projection the host sent for one model call. "Reusable" means the prologue and every earlier message are byte-identical to the previous call, which is what a provider prompt cache can reuse. A changed system prompt or tool declaration breaks the prefix for every message behind it.</p>
    ${items.map((call, i) => callNode(call, i))}
  </div>`;
}
/** Own selection, serial polling, stale-response cancellation and frozen readers. */
function App() {
  const [selected, setSelected] = useState(selection);
  const [paused, setPaused] = useState(false);
  const [hidden, setHidden] = useState(document.hidden);
  const [state, setState] = useState({ loading: true });
  const [filter, setFilter] = useState('');
  const [body, setBody] = useState(null);
  const [cursor, setCursor] = useState('');
  const [refresh, setRefresh] = useState(0);
  const heading = useRef(null);
  const activePoll = useRef(null);
  function stopPolling() { activePoll.current?.(); activePoll.current = null; }
  function openBody(resource) { stopPolling(); setBody(resource); }
  const { conversation, view } = selected;
  const selectionKey = conversation + '\n' + view;
  const latestSelection = useRef(selectionKey);
  latestSelection.current = selectionKey;
  const processScope = view === 'logs' || view === 'requests';
  useEffect(() => {
    /** Follow browser history without silently selecting a different conversation. */
    function pop() { stopPolling(); const next = selection(); latestSelection.current = next.conversation + '\n' + next.view; setSelected(next); setState({ loading: true }); setBody(null); setCursor(''); }
    /** Pause background work as soon as the document becomes hidden. */
    function visibility() { if (document.hidden) stopPolling(); setHidden(document.hidden); }
    window.addEventListener('popstate', pop); document.addEventListener('visibilitychange', visibility);
    return () => { window.removeEventListener('popstate', pop); document.removeEventListener('visibilitychange', visibility); };
  }, []);
  useEffect(() => {
    document.title = `${label(view)} · Diagnostics · pigasus`;
    setFilter(''); setBody(null); setState({ loading: true });
  }, [conversation, view]);
  useEffect(() => {
    if (hidden || document.hidden || paused || body) return;
    const stop = serialPoll(async signal => {
      // Settled batches avoid a rejected parallel request leaving live work behind.
      const [capResult, listResult] = await Promise.allSettled([api('capabilities', signal), api('conversations', signal)]);
      if (signal.aborted || latestSelection.current !== selectionKey) return;
      const capabilities = capResult.status === 'fulfilled' ? capResult.value : capResult.reason.evidence;
      const conversations = listResult.status === 'fulfilled' ? listResult.value : null;
      const query = new URLSearchParams({ limit: '100' });
      if (cursor) query.set('cursor', cursor);
      if (processScope) query.set('scope', 'process'); else if (conversation) query.set('conversation', conversation);
      let snapshot = null, current = null, error = '';
      try {
        // Process views remain independent of an invalid conversation deep link.
        if (!processScope && conversation) {
          if (['summary', 'context'].includes(view)) snapshot = await api(`snapshot?conversation=${encodeURIComponent(conversation)}`, signal);
          else current = await api(`${view}?${query}`, signal);
        } else if (processScope) current = await api(`${view}?${query}`, signal);
      } catch (failure) {
        error = failure.message;
        if (['summary', 'context'].includes(view)) snapshot = failure.evidence; else current = failure.evidence;
      }
      if (signal.aborted || latestSelection.current !== selectionKey) return;
      if (capResult.status === 'rejected' || listResult.status === 'rejected') {
        error ||= (capResult.status === 'rejected' ? capResult.reason : listResult.reason).message;
      }
      setState(previous => ({ capabilities: capabilities ?? previous.capabilities, conversations: conversations ?? previous.conversations,
        snapshot: error && snapshot == null ? previous.snapshot : snapshot,
        current: error && current == null ? previous.current : current, loading: false,
        lastSuccess: error ? previous.lastSuccess : new Date(), error }));
      if (error) throw new Error(error);
    }, { onError: error => { if (latestSelection.current === selectionKey) setState(previous => ({ ...previous, loading: false, error: error.message })); } });
    activePoll.current = stop;
    return () => { stop(); if (activePoll.current === stop) activePoll.current = null; };
  }, [conversation, view, paused, hidden, body, cursor, refresh]);
  /** Navigate and reset page-specific state without putting credentials in history. */
  function navigate(next) {
    stopPolling();
    latestSelection.current = next.conversation + '\n' + next.view;
    history.pushState(null, '', viewURL(next.conversation, next.view)); setState({ loading: true }); setSelected(next); setCursor(''); setBody(null);
    requestAnimationFrame(() => heading.current?.focus());
  }
  const caps = state.capabilities;
  const conversations = rowsOf(state.conversations, 'conversations');
  const current = ['summary', 'context'].includes(view) ? state.snapshot : state.current;
  const value = payload(current);
  const content = view === 'context' ? (value && Object.hasOwn(value, 'context') ? value.context : value?.accounting ?? null) : view === 'summary' ? value?.summary ?? value : value;
  const availability = caps?.views?.[view];
  const nextCursor = state.current?.nextCursor ?? value?.nextCursor;
  return html`<a class="skip" href="#main">Skip to evidence</a><header class="topbar"><a class="brand" href="/">pigasus <span> / diagnostics</span></a><a href="/">Back to chat ↗</a></header>
    <div class="workspace"><aside class="sidebar"><div><p class="eyebrow">Observe / inspect</p><h1>Diagnostics</h1><p class="muted">Read-only evidence from this instance.</p></div>
    <nav aria-label="Diagnostic views">${VIEWS.map((v, i) => html`<a key=${v} href=${viewURL(conversation, v)} aria-current=${view === v ? 'page' : undefined} onClick=${e => { if (e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) { e.preventDefault(); navigate({ conversation, view: v }); } }}><span class="nav-number">0${i + 1}</span>${label(v)}</a>`)}</nav><p class="sidebar-note">Bodies may contain credentials, prompts, or private file content. Share with care.</p></aside>
    <main id="main" tabIndex="-1"><section class="toolbar"><label class="conversation" for="conversation">Conversation<select id="conversation" value=${conversation} onChange=${e => navigate({ view, conversation: e.currentTarget.value })}><option value="">Select a conversation</option>${conversation && !conversations.some(c => (c.id ?? c.conversationId) === conversation) && html`<option value=${conversation}>${conversation} (requested)</option>`}${conversations.map(c => html`<option key=${c.id ?? c.conversationId} value=${c.id ?? c.conversationId}>${c.title ?? c.name ?? c.id ?? c.conversationId}</option>`)}</select></label><button aria-pressed=${paused} onClick=${() => { stopPolling(); setPaused(p => !p); }}>${paused ? 'Resume updates' : 'Pause updates'}</button><button onClick=${() => setRefresh(n => n + 1)} disabled=${hidden || paused || !!body}>Refresh</button></section>
    <div class="section-head"><div><p class="eyebrow">${processScope ? 'Process scope · all conversations, retries and subagents' : conversation ? `Conversation · ${conversation}` : 'Conversation scope'}</p><h2 ref=${heading} tabIndex="-1">${label(view)}</h2></div><span class="badge">${caps?.backend ?? caps?.mode ?? 'Backend pending'}</span></div>
    <p class="refresh-status">${hidden ? 'Updates paused while hidden.' : paused ? 'Updates paused.' : body ? 'Updates paused while reading.' : 'Auto refresh · 2 seconds'} ${state.lastSuccess ? `Last success ${state.lastSuccess.toLocaleTimeString()}` : ''} ${current?.revision != null ? `· revision ${current.revision}` : ''}</p>
    ${state.error && html`<p class="error" role="alert">${state.error} ${state.lastSuccess ? 'Last successful refresh is stale.' : 'No evidence loaded.'} Refresh will retry with backoff.</p>`}
    ${state.loading && html`<p role="status">Loading captured evidence…</p>`}
    ${availability ? html`<${Availability} value=${{ availability }}/>` : html`<${Availability} value=${state.capabilities}/>`}<${Availability} value=${current}/>
    ${!conversation && !processScope ? html`<div class="empty"><h3>Choose a conversation</h3><p>Select a conversation above to inspect its ${label(view).toLowerCase()}. Logs and Requests show the retained process scope independently.</p></div>` : current && html`<div class="evidence">
      ${(current?.truncated || value?.truncated) && html`<p class="notice">Truncated: only the retained portion is available.</p>`}
       ${['requests', 'logs', 'trajectory'].includes(view) ? html`<search><label class="filter" for="evidence-filter">Filter this page<input id="evidence-filter" type="search" value=${filter} onInput=${e => setFilter(e.currentTarget.value)} placeholder="Find captured evidence…"/></label></search><${EvidenceList} value=${current} view=${view} filter=${filter} openBody=${openBody} conversation=${conversation}/><div class="page-controls">${cursor && html`<button onClick=${() => setCursor('')}>First page</button>`}${nextCursor && html`<button onClick=${() => setCursor(String(nextCursor))}>Next retained page</button>`}</div>${view === 'requests' && html`<details><summary>Process request statistics</summary><${Facts} value=${value?.statistics ?? value?.stats ?? value?.performance}/></details>`}` : view === 'prompt' ? value == null ? html`<p class="muted">No captured prompt evidence.</p>` : html`<p class="notice">Actual captured host projection · ${value?.capturedAt ?? 'capture time unavailable'}. This projection may differ from the final HTTP request.</p><${PromptTree} value=${current} conversation=${conversation} openBody=${openBody}/>` : view === 'wire' ? html`<${WireHistory} value=${current} conversation=${conversation} openBody=${openBody}/>` : html`<${Facts} value=${content}/>`}
    </div>`}
    ${body && html`<${BodyReader} key=${conversation + body.path} resource=${body} conversation=${conversation} close=${() => setBody(null)}/>`}
    <footer>Evidence is bounded by server retention. Missing or uncollected facts remain unavailable. ${current?.generatedAt ? `Generated ${current.generatedAt}` : ''}</footer></main></div>`;
}
render(html`<${App}/>`, document.getElementById('app'));
