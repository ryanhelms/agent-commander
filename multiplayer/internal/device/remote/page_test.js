// Behaviour checks for the Remote page (index.html), run by TestRemotePageKeepsPlace with Node:
//
//   node remote/page_test.js remote/index.html
//
// The page's own script runs unchanged against a small stand-in for the browser: the static markup is
// parsed into elements, the API is answered from a table, timers fire when a check says so, and layout
// is a plain stack of blocks with fixed heights. That is enough to check where the list is scrolled to
// and which row holds focus; the real rendering is checked on a phone.
'use strict';
const fs = require('fs');
const assert = require('assert');

const html = fs.readFileSync(process.argv[2], 'utf8');
const markup = /<body>([\s\S]*?)<script>/.exec(html)[1];
const source = /<script>([\s\S]*?)<\/script>/.exec(html)[1];

// Heights of the blocks that make up the page; a block not named here is as tall as its children.
const HEIGHTS = [
  [e => e.tagName === 'li' && e.classList.contains('need'), e => (e.getAttribute('data-answered') ? 150 : 200)],
  [e => e.tagName === 'li' && e.parent && e.parent.classList.contains('trace'), () => 30],
  [e => e.tagName === 'li', () => 120],
  [e => e.classList.contains('note'), () => 50],
  [e => e.classList.contains('note-act'), () => 60],
  [e => e.classList.contains('head'), () => 56],
  [e => e.classList.contains('strip'), () => 60],
  [e => e.classList.contains('alert'), () => 40],
  [e => e.classList.contains('band-head'), () => 30],
  [e => e.classList.contains('watch-meta') || e.classList.contains('watch-foot'), () => 40],
  [e => e.classList.contains('foot'), () => 50],
  [e => e.tagName === 'p' || e.tagName === 'h1', () => 20],
];

function browser(hash, server) {
  const win = { scrollY: 0, innerHeight: 600, listeners: {} };
  const doc = { hidden: false, activeElement: null };
  const timers = new Map();
  let nextTimer = 1;

  class Text { constructor(t) { this.text = String(t); this.parent = null; } }
  class El {
    constructor(tag) { this.tagName = tag; this.attrs = {}; this.kids = []; this.parent = null; this.listeners = {}; this.disabled = false;
      const el = this;
      this.style = { setProperty() {}, width: '' };
      this.classList = {
        list: () => (el.attrs.class || '').split(/\s+/).filter(Boolean),
        contains: c => el.classList.list().includes(c),
        add: c => { if (!el.classList.contains(c)) el.attrs.class = el.classList.list().concat(c).join(' '); },
        remove: c => { el.attrs.class = el.classList.list().filter(x => x !== c).join(' '); },
        toggle: (c, on) => (on ? el.classList.add(c) : el.classList.remove(c)),
      };
      this.dataset = new Proxy({}, {
        get: (_, k) => el.attrs['data-' + k],
        set: (_, k, v) => { el.attrs['data-' + k] = String(v); return true; },
        deleteProperty: (_, k) => { delete el.attrs['data-' + k]; return true; },
      });
    }
    get id() { return this.attrs.id; }
    get className() { return this.attrs.class || ''; }
    set className(v) { this.attrs.class = v; }
    get hidden() { return 'hidden' in this.attrs; }
    set hidden(v) { if (v) this.attrs.hidden = ''; else delete this.attrs.hidden; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    addEventListener(k, f) { (this.listeners[k] = this.listeners[k] || []).push(f); }
    click() { if (!this.disabled) (this.listeners.click || []).forEach(f => f.call(this)); }
    get children() { return this.kids.filter(k => k instanceof El); }
    get firstChild() { return this.kids[0] || null; }
    get lastChild() { return this.kids[this.kids.length - 1] || null; }
    get textContent() { return this.kids.map(k => (k instanceof El ? k.textContent : k.text)).join(''); }
    set textContent(v) { this.kids.forEach(k => { k.parent = null; }); this.kids = v === '' ? [] : [adopt(v, this)]; }
    set innerHTML(v) { this.textContent = ''; }
    append(...nodes) { nodes.forEach(n => this.kids.push(adopt(n, this))); }
    prepend(...nodes) { nodes.reverse().forEach(n => this.kids.unshift(adopt(n, this))); }
    remove() { if (!this.parent) return; this.parent.kids = this.parent.kids.filter(k => k !== this); this.parent = null; }
    replaceWith(n) { const p = this.parent, i = p.kids.indexOf(this); if (n.parent) n.remove(); p.kids[i] = n; n.parent = p; this.parent = null; }
    contains(n) { for (; n; n = n.parent) if (n === this) return true; return false; }
    get isConnected() { return root.contains(this); }
    focus() { doc.activeElement = this; }
    all(out = []) { this.children.forEach(c => { out.push(c); c.all(out); }); return out; }
    querySelectorAll(sel) { const parts = sel.trim().split(/\s+/); return this.all().filter(e => matches(e, parts, this)); }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    getBoundingClientRect() { return { top: offset(this) - win.scrollY }; }
  }
  function adopt(n, parent) {
    if (!(n instanceof El) && !(n instanceof Text)) n = new Text(n);
    if (n.parent) n.parent.kids = n.parent.kids.filter(k => k !== n);
    n.parent = parent; return n;
  }
  function simple(e, s) {
    const m = /^([a-z0-9]*)((?:\.[\w-]+)*)(?:\[([\w-]+)(?:=([^\]]*))?\])?$/.exec(s);
    if (!m) throw new Error('selector not supported: ' + s);
    if (m[1] && e.tagName !== m[1]) return false;
    if (m[2] && !m[2].slice(1).split('.').every(c => e.classList.contains(c))) return false;
    if (m[3] && (!(m[3] in e.attrs) || (m[4] !== undefined && e.attrs[m[3]] !== m[4]))) return false;
    return true;
  }
  function matches(e, parts, scope) {
    if (!simple(e, parts[parts.length - 1])) return false;
    let at = e.parent;
    for (let i = parts.length - 2; i >= 0; i--) {
      while (at && at !== scope && !simple(at, parts[i])) at = at.parent;
      if (!at || at === scope) return false;
      at = at.parent;
    }
    return true;
  }

  // Layout: blocks stack; a hidden block takes no room.
  function height(e) {
    if (!(e instanceof El) || e.hidden) return 0;
    const fixed = HEIGHTS.find(h => h[0](e));
    return fixed ? fixed[1](e) : e.children.reduce((sum, c) => sum + height(c), 0);
  }
  function offset(e) {
    let top = 0;
    for (; e.parent; e = e.parent) {
      if (HEIGHTS.some(h => h[0](e.parent))) { top = 0; continue; } // inside a fixed block: the block's own top
      for (const sib of e.parent.kids) { if (sib === e) break; top += height(sib); }
    }
    return top;
  }
  win.scrollTo = (x, y) => { win.scrollY = Math.max(0, Math.min(y, Math.max(0, height(root) - win.innerHeight))); };
  win.scrollBy = (x, y) => win.scrollTo(0, win.scrollY + y);
  win.addEventListener = (k, f) => { win.listeners[k] = f; };

  // The static markup.
  const root = new El('body');
  let at = root;
  const VOID = /^(meta|br|circle|path)$/;
  markup.replace(/<!--[\s\S]*?-->|<\/([\w-]+)>|<([\w-]+)((?:\s+[\w-]+(?:="[^"]*")?)*)\s*\/?>|([^<]+)/g, (all, close, open, attrs, text) => {
    if (close) at = at.parent;
    else if (open) {
      const e = new El(open);
      (attrs || '').replace(/([\w-]+)(?:="([^"]*)")?/g, (_, k, v) => { e.attrs[k] = v || ''; });
      at.append(e);
      if (!VOID.test(open)) at = e;
    } else if (text && text.trim()) at.append(text.trim());
  });
  assert.strictEqual(at, root, 'the page markup is balanced');

  doc.body = root;
  doc.documentElement = { get scrollHeight() { return height(root); } };
  doc.getElementById = id => root.all().find(e => e.attrs.id === id) || null;
  doc.createElement = tag => new El(tag);
  doc.querySelectorAll = sel => root.querySelectorAll(sel);
  doc.addEventListener = () => {};
  const loc = {
    value: hash,
    get hash() { return this.value; },
    set hash(v) { v = v && v[0] !== '#' ? '#' + v : v; if (v === this.value) return; this.value = v; win.listeners.hashchange(); },
  };
  const calls = [];
  const fetch = (path, init) => {
    calls.push({ path, method: init.method, headers: init.headers });
    return Promise.resolve().then(() => server(path, init)).then(r => ({ status: r.status || 200, json: () => Promise.resolve(r.body) }));
  };
  const env = {
    window: win, document: doc, location: loc, history: { scrollRestoration: 'auto' }, fetch,
    setTimeout: f => { timers.set(nextTimer, f); return nextTimer++; },
    clearTimeout: id => timers.delete(id),
    setInterval: () => 0,
  };
  new Function(...Object.keys(env), source)(...Object.values(env));

  const settle = async () => { for (let i = 0; i < 20; i++) await new Promise(r => setImmediate(r)); };
  return {
    win, doc, loc, calls, env, settle,
    $: id => doc.getElementById(id),
    find: sel => root.querySelectorAll(sel),
    top: e => e.getBoundingClientRect().top,
    // Lets the page's pending timers (the 5 s read, the 2 s watch read) run once.
    async timers() { const due = [...timers.values()]; timers.clear(); due.forEach(f => f()); await settle(); },
    button: (label) => root.all().find(e => e.tagName === 'button' && e.getAttribute('aria-label') === label),
  };
}

// The Mac's answers.
function mac() {
  const now = Date.now();
  const approval = (id, who) => ({ server: 'studio', approval: { id, handle: who, action: 'agent.prompt', resource: 'wk-' + id, summary: 'Run the tests',
    arrived: new Date(now - 60000).toISOString(), expires: new Date(now + 600000).toISOString() } });
  const state = {
    approvals: [approval('a1', 'maya'), approval('a2', 'omar'), approval('a3', 'ines')],
    watchable: Array.from({ length: 12 }, (_, i) => ({ server: 'studio', resource: { id: 'wk-' + i, name: 'Worker ' + i, owner: 'maya', handle: 'maya', kind: 'worker', actions: ['agent.watch'] } })),
    refuse: null, watchError: null, approval,
  };
  const ok = data => ({ body: { ok: true, data } });
  state.answer = (path, init) => {
    if (path === '/api/overview') return ok({ servers: [{ id: 'studio', name: 'Studio relay', state: 'online', signedIn: true }], approvals: state.approvals, handoffs: {} });
    if (path === '/api/activity') return ok({ events: Array.from({ length: 6 }, (_, i) => ({ server: 'studio', seq: i, at: new Date(now).toISOString(), kind: 'request', actor: 'maya', detail: 'Asked ' + i })), cursor: 'c', unseen: 0 });
    if (path === '/api/handoffs') return ok({ studio: { handoffs: [{ id: 'h1', title: 'Fix the build', resource: 'wk-3', state: 'running', at: new Date(now).toISOString() }] } });
    if (path === '/api/watchable') return ok({ resources: state.watchable });
    if (path.startsWith('/api/watch/')) {
      if (state.watchError) return { body: { ok: false, error: state.watchError } };
      return ok({ status: 'completed', events: [{ at: new Date(now).toISOString(), kind: 'message', text: 'line' }], cursor: '1', state: 'running' });
    }
    const m = /^\/api\/approvals\/studio\/([^/]+)\/(approve|deny)$/.exec(path);
    if (m && init.method === 'POST') {
      if (state.refuse) return { body: { ok: false, error: state.refuse } };
      state.approvals = state.approvals.filter(a => a.approval.id !== m[1]);
      return ok({});
    }
    throw new Error('unexpected call: ' + path);
  };
  return state;
}

const checks = [];
const check = (name, run) => checks.push([name, run]);

check('Back from a watched worker returns to the same row, scroll position and focus', async () => {
  const m = mac(), b = browser('', m.answer);
  await b.settle();
  assert.strictEqual(b.env.history.scrollRestoration, 'manual', 'the page restores the position itself');
  const watch = b.button('Watch Worker 8');
  b.win.scrollTo(0, b.top(watch) - 250);
  const y = b.win.scrollY, top = b.top(watch);
  assert.ok(y > 600, 'the list is scrolled well down: ' + y);
  watch.click();
  await b.settle();
  assert.strictEqual(b.loc.hash, '#watch/studio/wk-8');
  assert.strictEqual(b.$('home').hidden, true);
  assert.strictEqual(b.win.scrollY, 0, 'the watch view opens at the top');
  await b.timers();
  b.win.scrollTo(0, 40); // reading the trace must not change where the list returns to

  // While the worker was watched, an approval arrived: the list is 200 px taller above the row.
  m.approvals.unshift(m.approval('a4', 'lena'));
  b.$('back').click();
  assert.strictEqual(b.$('home').hidden, false);
  assert.strictEqual(b.win.scrollY, y, 'Back restores the scroll position at once');
  assert.strictEqual(b.doc.activeElement.getAttribute('aria-label'), 'Watch Worker 8', 'focus returns to the row that was pressed');
  await b.settle();
  const again = b.button('Watch Worker 8');
  assert.strictEqual(b.top(again), top, 'the row stays where it was after the list is read again');
  assert.strictEqual(b.win.scrollY, y + 200, 'the new approval above is taken up by the scroll offset');
  assert.strictEqual(b.$('c-needs').textContent, '4');
});

check('Back from a hand-off’s worker returns to the hand-off row', async () => {
  const m = mac(), b = browser('', m.answer);
  await b.settle();
  const watch = b.button('Watch wk-3');
  b.win.scrollTo(0, b.top(watch) - 100);
  const y = b.win.scrollY;
  watch.click();
  await b.settle();
  b.loc.hash = ''; // the browser's own Back
  assert.strictEqual(b.win.scrollY, y);
  assert.strictEqual(b.doc.activeElement.getAttribute('aria-label'), 'Watch wk-3');
});

check('A watch link opened directly has no earlier position: Back opens the list at the top', async () => {
  const m = mac(), b = browser('#watch/studio/wk-5', m.answer);
  await b.settle();
  assert.strictEqual(b.$('watch').hidden, false);
  assert.strictEqual(b.$('w-title').textContent, 'Worker 5');
  b.win.scrollTo(0, 30);
  b.$('back').click();
  await b.settle();
  assert.strictEqual(b.$('home').hidden, false);
  assert.strictEqual(b.win.scrollY, 0);
  assert.ok(b.button('Watch Worker 5'), 'the list is drawn');
});

check('A worker that can’t be watched says why, and Back still returns to the row', async () => {
  const m = mac(), b = browser('', m.answer);
  await b.settle();
  m.watchError = 'no grant for agent.watch';
  const watch = b.button('Watch Worker 10');
  b.win.scrollTo(0, b.top(watch) - 300);
  const y = b.win.scrollY;
  watch.click();
  await b.settle();
  assert.match(b.$('w-note').textContent, /Couldn't read this worker\. No grant for agent\.watch\./);
  assert.match(b.$('w-note').textContent, /Try again/);
  assert.strictEqual(b.$('w-foot').textContent, 'Stopped');
  b.$('back').click();
  assert.strictEqual(b.win.scrollY, y);
  assert.strictEqual(b.doc.activeElement.getAttribute('aria-label'), 'Watch Worker 10');
});

check('An answered approval keeps its place with its outcome until Refresh is pressed', async () => {
  const m = mac(), b = browser('', m.answer);
  await b.settle();
  const approve = b.button('Approve: Request from omar');
  const row = b.find('.need').find(e => e.contains(approve));
  b.win.scrollTo(0, 150);
  const y = b.win.scrollY, top = b.top(row);
  approve.click();
  assert.strictEqual(approve.textContent, 'Approving…');
  await b.settle();

  const post = b.calls.find(c => c.method === 'POST');
  assert.strictEqual(post.path, '/api/approvals/studio/a2/approve');
  assert.strictEqual(post.headers['X-Commander-Remote'], '1');
  assert.ok(row.isConnected, 'the answered row is still in the list');
  assert.strictEqual(b.top(row), top, 'the answered row keeps its place');
  assert.strictEqual(b.win.scrollY, y, 'the list does not scroll');
  assert.match(row.querySelector('.outcome').textContent, /^Approved\d\d:\d\d$/, 'the outcome and its time are on the row');
  assert.strictEqual(row.querySelectorAll('button').length, 0, 'an answered row has no buttons');
  assert.strictEqual(b.$('announce').textContent, 'Approved: Request from omar.');
  assert.strictEqual(b.doc.activeElement, row, 'focus stays on the answered row');
  assert.strictEqual(b.$('c-needs').textContent, '2', 'it no longer counts as waiting');
  assert.strictEqual(b.$('ro-app').textContent.replace('Approvals', ''), '2');

  // The 5 s read leaves the answered row and the scroll position alone.
  await b.timers();
  assert.ok(row.isConnected);
  assert.strictEqual(b.top(row), top);
  assert.strictEqual(b.win.scrollY, y);

  // Deny the next one; then the pressed Refresh clears both answered rows.
  const deny = b.button('Deny: Request from maya'), denied = b.find('.need').find(e => e.contains(deny));
  deny.click();
  await b.settle();
  assert.strictEqual(b.doc.activeElement, denied, 'focus moves to the row answered last');
  assert.strictEqual(b.find('.outcome').length, 2);
  assert.match(b.$('needs').textContent, /Denied/);
  assert.strictEqual(b.$('c-needs').textContent, '1');
  b.$('refresh').click();
  await b.settle();
  assert.strictEqual(b.find('.outcome').length, 0);
  assert.strictEqual(b.find('.need').length, 1);
  assert.strictEqual(b.$('c-needs').textContent, '1');
});

check('Answering the last approval says nothing else is waiting', async () => {
  const m = mac(), b = browser('', m.answer);
  m.approvals = [m.approval('a1', 'maya')];
  await b.settle();
  b.button('Approve: Request from maya').click();
  await b.settle();
  assert.strictEqual(b.$('c-needs').textContent, '0');
  assert.match(b.$('needs').textContent, /Approved/);
  assert.match(b.$('needs').textContent, /Nothing else is waiting for you\./);
  b.$('refresh').click();
  await b.settle();
  assert.match(b.$('needs').textContent, /Nothing is waiting for you\./);
});

check('An approval answered elsewhere leaves the list without moving what is on screen', async () => {
  const m = mac(), b = browser('', m.answer);
  await b.settle();
  const watch = b.button('Watch Worker 6');
  b.win.scrollTo(0, b.top(watch) - 200);
  const top = b.top(watch), y = b.win.scrollY;
  m.approvals = m.approvals.slice(1); // answered on the Mac
  await b.timers();
  assert.strictEqual(b.find('.need').length, 2);
  assert.strictEqual(b.top(b.button('Watch Worker 6')), top);
  assert.strictEqual(b.win.scrollY, y - 200);
});

check('An approval that can no longer be answered keeps its row, its buttons and the reason', async () => {
  const m = mac(), b = browser('', m.answer);
  await b.settle();
  m.refuse = 'this request has expired';
  const approve = b.button('Approve: Request from omar');
  const row = b.find('.need').find(e => e.contains(approve));
  b.win.scrollTo(0, 150);
  const y = b.win.scrollY, top = b.top(row);
  approve.click();
  await b.settle();
  assert.strictEqual(row.querySelector('.fail').textContent, "Couldn't approve. This request has expired.");
  assert.strictEqual(approve.textContent, 'Approve');
  assert.strictEqual(approve.disabled, false);
  assert.strictEqual(row.querySelectorAll('.outcome').length, 0);
  assert.strictEqual(b.top(row), top);
  assert.strictEqual(b.win.scrollY, y);
  assert.strictEqual(b.$('c-needs').textContent, '3');
});

(async () => {
  let failed = 0;
  for (const [name, run] of checks) {
    try { await run(); console.log('ok   ' + name); } catch (e) { failed++; console.log('FAIL ' + name + '\n     ' + String(e.message).replace(/\n/g, '\n     ')); }
  }
  process.exit(failed ? 1 : 0);
})();
