import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { createServer } from 'node:net';

async function until(predicate, description) {
  for (let attempt = 0; attempt < 100; attempt++) {
    if (await predicate()) return;
    await delay(70);
  }
  throw new Error('Timed out: ' + description);
}

async function connect(child, log) {
  let failure;
  child.once('error', error => { failure = error; });
  await until(() => {
    if (failure) throw failure;
    return log.text.includes('DevTools listening on ws://127.0.0.1:');
  }, 'local browser started');
  const port = /DevTools listening on ws:\/\/127\.0\.0\.1:(\d+)/.exec(log.text)[1];
  // Newer Chromium builds expose the DevTools endpoint before the initial
  // page target is registered; poll /json/list until a page target appears.
  let pageTarget;
  await until(async () => {
    const tabs = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json().catch(() => []);
    pageTarget = tabs.find(item => item.type === 'page');
    return Boolean(pageTarget);
  }, 'browser page target');
  const socket = new WebSocket(pageTarget.webSocketDebuggerUrl);
  await once(socket, 'open');
  let sequence = 0;
  const pending = new Map();
  const events = new Set();
  socket.addEventListener('message', event => {
    const result = JSON.parse(event.data);
    if (pending.has(result.id)) pending.get(result.id)(result);
    if (result.method) for (const listener of events) listener(result);
  });
  async function send(method, params = {}) {
    const id = ++sequence;
    let timer;
    const reply = await new Promise((resolve, reject) => {
      timer = setTimeout(() => reject(new Error('Browser request timed out: ' + method)), 8_000);
      pending.set(id, resolve);
      socket.send(JSON.stringify({ id, method, params }));
    }).finally(() => {
      clearTimeout(timer);
      pending.delete(id);
    });
    if (reply.error) throw new Error(reply.error.message);
    return reply.result;
  }
  return {
    close: () => socket.close(), send,
    onEvent: listener => { events.add(listener); return () => events.delete(listener); },
    async evaluate(action) {
      const outcome = await send('Runtime.evaluate', {
        expression: '(' + action.toString() + ')()', returnByValue: true, awaitPromise: true,
      });
      if (outcome.exceptionDetails) throw new Error(outcome.exceptionDetails.exception?.description ?? outcome.exceptionDetails.text);
      return outcome.result.value;
    },
  };
}

const directory = await mkdtemp(join(tmpdir(), 'ribbonrelay-browser-'));
const address = createServer().listen(0, '127.0.0.1');
await once(address, 'listening');
const port = address.address().port;
await new Promise(resolve => address.close(resolve));
const serverBinary = join(directory, process.platform === 'win32' ? 'ribbonrelay.exe' : 'ribbonrelay');
execFileSync('go', ['build', '-o', serverBinary, './cmd/ribbonrelay']);
const server = spawn(serverBinary, ['-addr', '127.0.0.1:' + port, '-catalog', join(directory, 'cards.json')], { stdio: 'ignore' });
const browser = spawn(process.env.CHROMIUM_BIN ?? 'chromium', [
  '--headless', '--disable-gpu', '--remote-debugging-port=0', '--remote-debugging-address=127.0.0.1',
  '--window-size=1360,1024', '--user-data-dir=' + join(directory, 'profile'), 'about:blank',
], { stdio: ['ignore', 'ignore', 'pipe'], detached: true });
// Drain stderr from launch: a verbose/error-logging browser can otherwise fill
// the pipe buffer and block its own logging threads before connect() attaches.
const browserLog = { text: '' };
browser.stderr.on('data', chunk => { browserLog.text += chunk; });
const finished = new Promise(resolve => browser.once('close', resolve));
const exited = new Promise(resolve => server.once('close', resolve));
const origin = 'http://127.0.0.1:' + port;
let page;
try {
  await until(() => fetch(origin + '/healthz').then(res => res.ok).catch(() => false), 'weaving service');
  page = await connect(browser, browserLog);
  const evaluate = page.evaluate;
  await page.send('Page.navigate', { url: origin });
  await until(() => evaluate(() => document.querySelector('#draft [name=width]')?.value === '5'), 'editor is ready');
  await evaluate(() => document.querySelector('#draft').requestSubmit());
  await until(() => evaluate(() => document.querySelector('#plan-view canvas')), 'rendered actual weave');
  await evaluate(() => document.querySelector('#create-order').click());
  await until(() => evaluate(() => document.querySelector('#order-view .order-name')), 'first order');
  await evaluate(() => document.querySelector('#work').requestSubmit());
  await until(() => evaluate(() => document.querySelector('#studio-status').textContent.includes('已确认本批 2')), 'confirmed two real woven picks');
  await evaluate(() => document.querySelector('#transcript').click());
  await until(() => evaluate(() => document.querySelector('#row-view').textContent.includes('实织确认记录')), 'order transcript');
  await evaluate(() => {
    document.querySelector('[data-panel=resize]').click();
    const form = document.querySelector('#width-form');
    form.elements.namedItem('width').value = '3';
    form.elements.namedItem('anchor').value = 'right';
    form.requestSubmit();
  });
  await until(() => evaluate(() => document.querySelectorAll('#resize-comparison canvas').length === 2), 'original and resized proof');
  assert.match(await evaluate(() => document.querySelector('#resize-numbers').textContent), /裁去-1 至 0/);
  await evaluate(() => document.querySelector('#adopt-width').click());
  assert.equal(await evaluate(() => document.querySelector('#draft [name=width]').value), '3');
  await evaluate(() => {
    document.querySelector('[data-panel=library]').click();
    const form = document.querySelector('#card-form');
    form.elements.namedItem('name').value = '蓝边打样';
    form.elements.namedItem('maker').value = '样稿织工';
    form.elements.namedItem('tags').value = '试织';
    form.requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#history').textContent.includes('第 1 版')), 'file-backed draft catalog');
  await evaluate(() => {
    document.querySelector('[data-panel=studio]').click();
    document.querySelector('#draft [name=picks]').value = '7';
    document.querySelector('[data-panel=library]').click();
    const form = document.querySelector('#card-form');
    form.elements.namedItem('change').value = '减一道纬';
    form.requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#history').textContent.includes('第 2 版')), 'revision added');
  await evaluate(() => {
    const controls = document.querySelectorAll('#history table tbody tr button');
    controls[2].click();
  });
  assert.equal(await evaluate(() => document.querySelector('#draft [name=picks]').value), '8');
  await evaluate(() => {
    document.querySelector('[data-panel=materials]').click();
    document.querySelector('#estimator').requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#material-result').textContent.includes('整批总用量')), 'material quantity report');
  await evaluate(() => {
    document.querySelector('[data-panel=finish]').click();
    document.querySelector('#finish-form').requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#finish-status').textContent.includes('24 个可见交点')), 'finished weave construction stats');
  await page.send('Page.reload');
  await until(() => evaluate(() => document.querySelector('#draft [name=width]')?.value === '5'), 'real page reloaded');
  await evaluate(() => document.querySelector('[data-panel=library]').click());
  await until(() => evaluate(() => document.querySelector('#cards').textContent.includes('蓝边打样')), 'catalog entries reopened');

  // Segmented order desk: one leader spliced before the repeated flower block,
  // the flower woven the requested number of times, one finishing mark after.
  // The default form mirrors examples/band-order.json (3 + 2*3 + 2 = 11 picks).
  await evaluate(() => document.querySelector('[data-panel=band]').click());
  await until(() => evaluate(() => document.querySelector('#band-form [name=b_width]')?.value === '5'), 'band desk ready');
  await evaluate(() => document.querySelector('#band-form').requestSubmit());
  await until(() => evaluate(() => document.querySelector('#band-view canvas') &&
    document.querySelector('#band-view').textContent.includes('校样偏差定位 · 0 处')), 'band compile and clean segment proof');
  const segmentRowCount = await evaluate(() => {
    const block = Array.from(document.querySelectorAll('#band-view details'))
      .find(item => item.querySelector('summary')?.textContent.includes('分段接线表'));
    return block ? block.querySelectorAll('table tbody tr').length : -1;
  });
  assert.equal(segmentRowCount, 3);
  assert.match(await evaluate(() => document.querySelector('#band-view .metrics').textContent), /总纬数\s*11/);
  assert.match(await evaluate(() => document.querySelector('#band-view').textContent), /引线纹[\s\S]*主花[\s\S]*收尾标记/);
  await evaluate(() => document.querySelector('#band-order').click());
  await until(() => evaluate(() => /band-\d+ · 分段花带/.test(document.querySelector('#band-order-view .order-name')?.textContent ?? '')), 'band work order opened');
  await evaluate(() => {
    const form = document.querySelector('#band-work');
    form.elements.namedItem('count').value = '3';
    form.requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#band-status').textContent.includes('已确认本批 3')), 'band batch of three confirmed');
  assert.match(await evaluate(() => document.querySelector('#band-row-view').textContent), /本批实织/);

  // Lengthening the leader shifts absolute coordinates but must not change the
  // first flower's fixed opening: 6 + 2*3 + 2 = 14 picks, still a clean proof.
  await evaluate(() => {
    document.querySelector('#band-form [name=b_leader_picks]').value = '6';
    document.querySelector('#band-form').requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#band-status').textContent.includes('已校对 14 道纬')), 'longer leader recompiled');
  assert.equal(await evaluate(() => document.querySelector('#band-view').textContent.includes('校样偏差定位 · 0 处')), true);
  assert.match(await evaluate(() => document.querySelector('#band-view').textContent), /6 至 11/);

  // Corrupt one flower pick in the compile response (CDP interception) and let
  // the real inspect endpoint locate it: the desk must name the segment and the
  // pick inside that segment, plus the flower copy and in-flower pick.
  await page.send('Fetch.enable', { patterns: [{ urlPattern: '*/v1/band/compile', requestStage: 'Response' }] });
  const stopIntercept = page.onEvent(async message => {
    if (message.method !== 'Fetch.requestPaused') return;
    try {
      const paused = message.params;
      const body = await page.send('Fetch.getResponseBody', { requestId: paused.requestId });
      const plan = JSON.parse(body.base64Encoded ? Buffer.from(body.body, 'base64').toString('utf8') : body.body);
      plan.steps[7].weft = 'gold'; // absolute pick 7: 主花 segment local k=4, copy index 1, in-flower index 1 (second chart row)
      await page.send('Fetch.fulfillRequest', {
        requestId: paused.requestId,
        responseCode: 200,
        responseHeaders: [{ name: 'Content-Type', value: 'application/json' }],
        body: Buffer.from(JSON.stringify(plan)).toString('base64'),
      });
    } catch (error) {
      console.error('band intercept failed:', error);
    }
  });
  await evaluate(() => {
    document.querySelector('#band-form [name=b_leader_picks]').value = '3';
    document.querySelector('#band-form').requestSubmit();
  });
  await until(() => evaluate(() => document.querySelector('#band-view').textContent.includes('校样偏差定位 · 3 处')), 'tampered band deviations rendered');
  const deviationRows = await evaluate(() => {
    const block = Array.from(document.querySelectorAll('#band-view details'))
      .find(item => item.querySelector('summary')?.textContent.includes('校样偏差定位'));
    const table = block?.querySelector('table');
    return table ? Array.from(table.tBodies[0].rows, row =>
      Array.from(row.cells).map(cell => cell.textContent.trim())) : [];
  });
  assert.equal(deviationRows.length, 3);
  for (const row of deviationRows) {
    assert.equal(row[0], '2 · 主花');           // segment_index 1 + 1, segment name
    assert.equal(row[1], '4');                  // segment-local zero-based pick k=4 (absolute 7, leader offset 3)
    assert.equal(row[2], '第 2 朵 · 花内第 2 道'); // flower_index 1 / flower_pick 1, both zero-based -> Chinese ordinals +1
    assert.equal(row[3], '7');                  // absolute zero-based pick
    assert.equal(row[5], 'sand');               // expected fixed flower color
    assert.equal(row[6], 'gold');               // tampered observed weft
    assert.match(row[7], /^(经在上|纬在上)$/);
  }
  stopIntercept();
  await page.send('Fetch.disable');

  console.log('PASS: real weave preview and order, committed two picks, anchored resize, catalog revisions and loading history, yarn estimate and surface analysis; segmented band desk with continuous loom state, leader-length invariance and segment/pick deviation localization');
} finally {
  page?.close();
  // The browser uses a throwaway profile. SIGKILL the whole detached process
  // group so a Chromium graceful-shutdown stall cannot hang the acceptance run.
  try { process.kill(-browser.pid, 'SIGKILL'); } catch { browser.kill('SIGKILL'); }
  try { server.kill('SIGKILL'); } catch {}
  await Promise.allSettled([finished, exited]);
  await rm(directory, { recursive: true, force: true, maxRetries: 8, retryDelay: 200 });
}
