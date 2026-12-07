// Real Chrome / CDP integration with only Node built-ins. API facts are Go fixtures.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { once } from 'node:events';
if (!(await fetch(process.env.DEBUG_TEST_URL)).ok) throw Error('Fixture HTTP server is not reachable from Node');
const fixtureURL = process.env.DEBUG_TEST_URL;
const pageURL = fixtureURL;
const directory = await mkdtemp(join(tmpdir(), 'debug-browser-'));
const chrome = spawn(process.env.DEBUG_CHROME, ['--headless=new', '--no-first-run', '--no-default-browser-check', '--disable-background-networking', '--disable-extensions', '--disable-gpu', '--disable-renderer-backgrounding', '--remote-debugging-port=0', `--user-data-dir=${directory}`, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
let socket;
const watchdog = setTimeout(() => { console.error('Browser test exceeded 45 seconds'); chrome.kill('SIGKILL'); process.exitCode = 1; socket?.close(); }, 45000);
try {
  const endpoint = await new Promise((resolve, reject) => {
    let output = '';
    const timer = setTimeout(() => reject(Error('Chrome startup timeout: ' + output)), 20000);
    chrome.stderr.on('data', data => { output += data; const match = output.match(/DevTools listening on (ws:\/\/[^\s]+)/); if (match) { clearTimeout(timer); resolve(match[1]); } });
    chrome.on('error', reject);
    chrome.on('exit', code => { clearTimeout(timer); reject(Error('Chrome exited: ' + code + '\n' + output)); });
  });
  const browserURL = new URL(endpoint);
  const target = await (await fetch(`http://${browserURL.host}/json/new?about:blank`, { method: 'PUT' })).json();
  socket = new WebSocket(target.webSocketDebuggerUrl);
  await once(socket, 'open');
  let id = 0;
  const pending = new Map(), requests = [], errors = [], csp = [];
  const requestCount = () => requests.length;
  socket.addEventListener('message', ({ data }) => {
    const message = JSON.parse(data);
    if (message.id) {
      const operation = pending.get(message.id); pending.delete(message.id); clearTimeout(operation?.timeout);
      if (message.error) operation?.reject(Error(JSON.stringify(message.error))); else operation?.resolve(message.result);
    }
    if (process.env.DEBUG_BROWSER_VERBOSE && message.method === 'Network.responseReceived') console.log('response', message.params.response.status, message.params.response.url.replace(/token=[^&]+/, 'token=<redacted>'));
    if (message.method === 'Network.requestWillBeSent') { requests.push(message.params.request.url); if (process.env.DEBUG_BROWSER_VERBOSE) console.log('request', message.params.request.url.replace(/token=[^&]+/, 'token=<redacted>')); }
    if (process.env.DEBUG_BROWSER_VERBOSE && ['Network.loadingFailed', 'Runtime.exceptionThrown', 'Page.loadEventFired'].includes(message.method)) console.log(message.method, JSON.stringify(message.params));
    if (message.method === 'Runtime.exceptionThrown') errors.push(message.params.exceptionDetails.exception?.description || message.params.exceptionDetails.text);
    if (message.method === 'Log.entryAdded' && message.params.entry.source === 'security') csp.push(message.params.entry.text);
  });
  function call(method, params = {}) { return new Promise((resolve, reject) => { const key = ++id; pending.set(key, { resolve, reject, timeout: setTimeout(() => reject(Error('CDP timeout: ' + method)), 10000) }); socket.send(JSON.stringify({ id: key, method, params })); }); }
  async function evaluate(expression) {
    const result = await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (result.exceptionDetails) throw Error(JSON.stringify(result.exceptionDetails));
    return result.result.value;
  }
  async function waitFor(expression, message) {
    const deadline = Date.now() + 10000;
    while (Date.now() < deadline) { if (await evaluate(expression)) return; await new Promise(r => setTimeout(r, 40)); }
    throw Error(message + '\n' + await evaluate('document.body.innerText'));
  }
  const bodyText = 'document.body.innerText';
  async function view(name) {
    await evaluate(`document.querySelector('nav a[href*="view=${name}"]').click()`);
    await waitFor(`document.querySelector('h2')?.textContent === '${name[0].toUpperCase() + name.slice(1)}' && !${bodyText}.includes('Loading captured evidence')`, 'view did not load: ' + name);
  }
  await Promise.all([call('Runtime.enable'), call('Network.enable'), call('Page.enable'), call('Log.enable')]);
  await call('Page.bringToFront');
  await call('Page.navigate', {url:'data:text/html,<h1>Chrome probe</h1>'});
  await waitFor("document.body.innerText.includes('Chrome probe')", 'Chrome data navigation failed');
  console.log('Chrome attached; navigating to embedded debug handler');
  await call('Page.navigate', { url: pageURL + '&conversation=one' });
  await waitFor(`${bodyText}.includes('fixture-model')`, 'initial summary did not render');
  assert.equal(await evaluate("new URL(location.href).searchParams.has('token')"), false);
  assert.equal(await evaluate("!!document.querySelector('meta[name=debug-token]')"), false);
  assert.equal(await evaluate("localStorage.length + sessionStorage.length"), 0);
  assert.equal(await evaluate("document.querySelectorAll('nav a').length"), 7);
  assert.equal(await evaluate("document.querySelectorAll('h1').length"), 1);
  await evaluate("document.querySelector('nav a[href*=\"view=context\"]').focus()");
  await call('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await call('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await waitFor("document.querySelector('h2')?.textContent === 'Context' && !document.body.innerText.includes('Loading captured evidence')",'keyboard view navigation failed');
  await waitFor("document.activeElement === document.querySelector('h2')",'view heading did not receive keyboard focus');
  assert.ok(await evaluate(`${bodyText}.includes('Unavailable')`));
  await view('logs'); assert.ok(await evaluate(`${bodyText}.includes('Fixture log entry')`));
  await view('trajectory'); assert.ok(await evaluate(`${bodyText}.includes('Fixture step')`));
  await view('requests'); assert.ok(await evaluate(`${bodyText}.includes('https://fixture.invalid/llm')`));
  assert.equal(await evaluate("document.querySelectorAll('label:not([for])').length"), 0, 'controls need explicit label associations');
  await evaluate("document.querySelector('.evidence button').focus(); document.querySelector('.evidence button').click()");
  await waitFor("document.activeElement === document.querySelector('#reader-heading')", 'reader heading did not receive focus');
  await waitFor("document.querySelector('.body-text')?.textContent.includes('<script>')", 'saved request body did not render');
  assert.equal(await evaluate("!!document.querySelector('.reader script') || !!globalThis.pwned"), false);
  await evaluate("document.querySelector('.reader select').value='responseBody';document.querySelector('.reader select').dispatchEvent(new Event('change',{bubbles:true}))");
  await waitFor("document.querySelector('.body-text')?.textContent === 'fixture response'",'saved response body selector failed');
  await view('prompt');
  await evaluate("document.querySelector('.prompt-tree details').open = true; document.querySelector('.prompt-tree button').click()");
  await waitFor("document.querySelector('.body-text')?.textContent.includes('<img src=x')", 'reader did not load');
  assert.equal(await evaluate("!!document.querySelector('.reader img') || !!globalThis.pwned"), false);
  assert.ok(await evaluate(`${bodyText}.includes('Truncated:')`));
  await evaluate("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{throw Error('denied')}}});[...document.querySelectorAll('.reader button')].find(b=>b.textContent==='Copy text').click()");
  await waitFor(`${bodyText}.includes('Copy failed.')`, 'copy rejection was not reported');
  await new Promise(r=>setTimeout(r,100)); // Drain already-dispatched CDP binding events.
  const before = requestCount();
  await evaluate("document.querySelector('.reader select').value='json';document.querySelector('.reader select').dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('.body-text').scrollTop=12");
  await new Promise(r => setTimeout(r, 2300));
  assert.equal(requestCount(), before, 'polling continued while reading');
  assert.equal(await evaluate("document.querySelector('.reader select').value"), 'json');
  assert.ok(await evaluate(`${bodyText}.includes('not JSON')`));
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Close reader').click()");
  await waitFor(`${bodyText}.includes('Auto refresh')`, 'reader did not close');
  await evaluate("document.querySelector('.prompt-tree button').focus(); document.querySelector('.prompt-tree button').click()");
  await waitFor("document.activeElement === document.querySelector('#reader-heading')", 'reader did not take focus');
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Close reader').click()");
  await waitFor("document.activeElement === document.querySelector('.prompt-tree button')", 'reader did not restore trigger focus');
  // Wire renders one collapsible node per call, states the cache comparison as a
  // measurement, and fetches a part's text only when it is opened.
  await view('wire');
  assert.ok(await evaluate(`${bodyText}.includes('Conversation turns')`), 'wire turn count is missing');
  assert.ok(await evaluate(`${bodyText}.includes('Reusable prefix')`), 'wire cache comparison is missing');
  assert.ok(await evaluate(`${bodyText}.includes('cache reusable')`), 'wire cache verdict is missing');
  assert.ok(await evaluate(`${bodyText}.includes('Call 2')`), 'wire call list is missing');
  // Each part's digest lives inside its own collapsed node, so open them first.
  await evaluate("document.querySelectorAll('.prompt-tree details details').forEach(d => d.open = true)");
  assert.ok(await evaluate(`${bodyText}.includes('aaaa1111')`), 'wire prologue digest is not rendered');
  await evaluate("document.querySelector('.prompt-tree details button').click()");
  await waitFor("document.querySelector('.body-text')?.textContent.includes('fixture only')", 'wire saved body did not load');
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Close reader').click()");
  await waitFor(`${bodyText}.includes('Auto refresh')`, 'wire reader did not close');
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Pause updates').click()");
  await waitFor(`${bodyText}.includes('Updates paused.')`, 'pause did not apply');
  await new Promise(r=>setTimeout(r,100));
  const paused = requestCount();
  await new Promise(r => setTimeout(r, 2300)); assert.equal(requestCount(), paused, 'polling continued while paused');
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Resume updates').click()");
  await evaluate("Object.defineProperty(document, 'hidden', {configurable:true,value:true});document.dispatchEvent(new Event('visibilitychange'))");
  await waitFor(`${bodyText}.includes('paused while hidden')`, 'hidden state did not pause');
  await new Promise(r=>setTimeout(r,100));
  const hidden = requestCount();
  await new Promise(r => setTimeout(r, 2300)); assert.equal(requestCount(), hidden, 'polling continued while hidden');
  await evaluate("Object.defineProperty(document, 'hidden', {configurable:true,value:false});document.dispatchEvent(new Event('visibilitychange'))");
  await call('Page.navigate', { url: pageURL + '&conversation=missing&view=summary' });
  await waitFor(`${bodyText}.includes('Conversation not found: missing')`, 'invalid conversation not surfaced');
  assert.equal(await evaluate("document.querySelector('.conversation select').value"), 'missing');
  assert.equal(await evaluate(`${bodyText}.includes('fixture-model')`), false);
  await view('requests'); assert.ok(await evaluate(`${bodyText}.includes('https://fixture.invalid/llm')`), 'process requests blocked by invalid conversation');
  await call('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: false });
  assert.ok(await evaluate("getComputedStyle(document.querySelector('h1')).display !== 'none' && document.querySelector('h1').getBoundingClientRect().height > 0"),'mobile heading is hidden');
  assert.ok(await evaluate('document.documentElement.scrollWidth <= innerWidth'), 'horizontal page overflow at narrow viewport');
  await evaluate("document.querySelector('.conversation select').value='one';document.querySelector('.conversation select').dispatchEvent(new Event('change',{bubbles:true}))");
  await view('summary');
  await new Promise(r=>setTimeout(r,50));
  await evaluate("document.querySelector('.conversation select').value='two';document.querySelector('.conversation select').dispatchEvent(new Event('change',{bubbles:true}))");
  await waitFor(`${bodyText}.includes('fixture-model-two')`, 'second conversation did not load');
  await new Promise(r=>setTimeout(r,350));
  assert.equal(await evaluate(`${bodyText}.includes('fixture-model-one')`),false,'old response overwrote new selection');
  if (process.env.DEBUG_BROWSER_SCREENSHOT) { const image = await call('Page.captureScreenshot',{format:'png',captureBeyondViewport:true});await writeFile(process.env.DEBUG_BROWSER_SCREENSHOT,Buffer.from(image.data,'base64')); }
  assert.equal(errors.length, 0, errors.join('\n'));
  assert.equal(csp.length, 0, csp.join('\n'));
  assert.ok(requests.every(url => url.startsWith(new URL(pageURL).origin) || url === 'about:blank' || url.startsWith('data:text/html,')), 'external runtime request: ' + requests.join('\n'));
  console.log('PASS real Chrome fixture: seven views including the wire tree, offline modules, null facts, token cleanup, plaintext/truncation, frozen reader, pause/hidden, invalid conversation/process scope, narrow viewport.');
} finally {
  clearTimeout(watchdog);
  socket?.close();
  const exited = once(chrome, 'exit').catch(() => {});
  chrome.kill('SIGTERM');
  const killer = setTimeout(() => chrome.kill('SIGKILL'), 1500);
  await exited; clearTimeout(killer);
  await rm(directory, { recursive: true, force: true, maxRetries: 3 });
}
