'use strict';
/* OpenTTDAdmin web interface. Plain JavaScript without external dependencies. */

const S = {
  me: null, view: 'overview', game: {connected: false}, clients: [], companies: [], online: true,
  chat: [], chatEnd: false, unread: 0, console: [], consoleHistory: [], drafts: {}, chatTo: 'all',
  service: null, history: [], pick: null, metric: 'value', hours: 24, sort: ['value', -1],
  companyTab: 'development', company: null, vehicles: null, world: {}, worldTab: 'towns', worldFind: '', sorts: {}, shown: {}, playAs: null, goLive: null,
  settings: null, meta: null, cat: 'NETWORK', target: 'current', expert: false, find: '',
  saves: null, bans: null, admins: null, audit: null, log: null, recordTab: 'actions', live: 'off', busy: false,
  update: null, releases: null
};
// The colours OpenTTD uses for companies, in its own order.
const LIVERY = ['#1c4a8c', '#4c8d5c', '#d4708c', '#e8c030', '#c4242c', '#3c9cd8', '#4c9c24', '#345c1c', '#2c78dc', '#d0805c', '#686ca4', '#7454c8', '#f49018', '#80604c', '#8c8c8c', '#e4e4e4'];
const ICONS = {
  rules: 'M6 3h12v18H6zM9 8h6M9 12h6M9 16h3', messages: 'M3 5h15v14H5a2 2 0 0 1-2-2zM18 9h3v8a2 2 0 0 1-2 2M6 8h9v4H6zM6 15h9', status: 'M3 12h4l3-7 4 14 3-7h4', backups: 'M3 4h18v5H3zM5 9v11h14V9M10 13h4', trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5', close: 'M6 6l12 12M18 6L6 18', folder: 'M3 6h6l2 2h10v11H3z', network: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18',
  lock: 'M5 11h14v9H5zM8 11V8a4 4 0 0 1 8 0v3', terminal: 'M3 5h18v14H3zM7 9.500l3 2.5-3 2.500M12.5 15H17', share: 'M4 5h16v10H4zM9 19h6M12 15v4',
  copy: 'M9 9h11v11H9zM5 15H4V4h11v1', check: 'M5 12.500l4.500 4.500L19 7.500',
  home: 'M3 11.500 12 4l9 7.500M5.500 9.500V20h13V9.500M10 20v-5.500h4V20', overview: 'M4 13h6V4H4zM14 20h6v-9h-6zM4 20h6v-3H4zM14 7h6V4h-6z', live: 'M4 5h16v11H4zM9 20h6M10.5 8.5v4l3.5-2z', map: 'M9 4 3 6.5v13L9 17l6 3 6-2.5v-13L15 7zM9 4v13M15 7v13',
  players: 'M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c0-4 3-6 6.5-6s6.5 2 6.5 6M16 4.500a3.5 3.5 0 0 1 0 6.500M18.5 14.500c2 .8 3 2.7 3 5.5', companies: 'M4 20V9l6-4v15M10 20V9h10v11M3 20h18M14 13h2M14 16.500h2',
  world: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18', eye: 'M2 12s3.500-6 10-6 10 6 10 6-3.500 6-10 6S2 12 2 12zM12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z', eyeoff: 'M3 3l18 18M10 6.200A9.500 9.500 0 0 1 12 6c6.500 0 10 6 10 6a17 17 0 0 1-3 3.600M6.500 7.500C3.500 9.300 2 12 2 12s3.500 6 10 6c1.700 0 3.200-.4 4.500-1', more: 'M5 12h.01M12 12h.01M19 12h.01', pause: 'M8 5v14M16 5v14', play: 'M7 5l12 7-12 7z',
  chat: 'M4 5h16v11H10l-5 4v-4H4z', settings: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 4.500v5M9 14.500v5', saves: 'M5 4h11l3 3v13H5zM8 4v5h7V4M8 20v-6h8v6', console: 'M3 5h18v14H3zM7 9.500l3 2.5-3 2.500M12.5 15H17',
  quick: 'M13 3 5 14h6l-1 7 8-11h-6z', lock: 'M6 11h12v9H6zM8.500 11V8a3.500 3.500 0 0 1 7 0v3', unlock: 'M6 11h12v9H6zM8.500 11V7.500a3.500 3.500 0 0 1 6.800-1.200', restart: 'M19 12a7 7 0 1 1-2.200-5.100M19 4v4.500h-4.500', close: 'M6 6l12 12M18 6 6 18', swap: 'M4 8h15M15 4l4 4-4 4M20 16H5M9 12l-4 4 4 4', widen: 'M9 6l-6 6 6 6M15 6l6 6-6 6', narrow: 'M4 6l6 6-6 6M20 6l-6 6 6 6', full: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5', unfull: 'M9 4v5H4M20 9h-5V4M15 20v-5h5M4 15h5v5',
  mods: 'M12 3l8 4.500v9L12 21l-8-4.500v-9zM4 7.500l8 4.500 8-4.500M12 12v9', up: 'M12 19V6M6.500 11.500 12 6l5.500 5.500', down: 'M12 5v13M6.500 12.500 12 18l5.500-5.500',
  records: 'M6 3h9l4 4v14H6zM9 11h7M9 14.500h7M9 18h4', admins: 'M12 3l7 3v5c0 5-3 8-7 10-4-2-7-5-7-10V6zM9 12l2 2 4-4', updates: 'M12 4v11M7.500 10.500 12 15l4.500-4.500M4 19h16', menu: 'M4 7h16M4 12h16M4 17h16', theme: 'M20 14.500A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.500z', out: 'M14 4h5v16h-5M10 8l-4 4 4 4M6 12h9'
};
const VIEWS = ['overview', 'status', 'live', 'map', 'players', 'companies', 'world', 'chat', 'messages', 'rules', 'settings', 'mods', 'saves', 'backups', 'console', 'records', 'admins', 'updates'];
const HIDDEN_GROUPS = new Set(['STR_CONFIG_SETTING_INTERFACE', 'STR_CONFIG_SETTING_GRAPHICS', 'STR_CONFIG_SETTING_SOUND', 'STR_CONFIG_SETTING_ADVISORS', 'STR_CONFIG_SETTING_LOCALISATION']);

/* ---- helpers ---- */
function h(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'class') e.className = v;
    else if (k === 'style') Object.assign(e.style, v);
    else if (k in e && k !== 'list' && typeof v !== 'string') e[k] = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  e.append(...kids.flat(9).filter((x) => x != null && x !== false));
  return e;
}
function svg(tag, attrs, ...kids) {
  const e = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  e.append(...kids);
  return e;
}
const icon = (n) => { const s = svg('svg', {viewBox: '0 0 24 24', 'aria-hidden': 'true'}, svg('path', {d: ICONS[n]})); return s; };
const $ = (id) => document.getElementById(id);
const num = (n) => new Intl.NumberFormat(locale()).format(n);
const money = (n) => (n < 0 ? '−' : '') + '£' + new Intl.NumberFormat(locale(), {notation: Math.abs(n) >= 1e6 ? 'compact' : 'standard', maximumFractionDigits: 1}).format(Math.abs(n));
const bytes = (n) => new Intl.NumberFormat(locale(), {maximumFractionDigits: 1}).format(n / 1048576) + ' MB';
const when = (d) => new Date(d).toLocaleString(locale(), {dateStyle: 'medium', timeStyle: 'short'});
const clock = (d) => new Date(d).toLocaleTimeString(locale(), {hour: '2-digit', minute: '2-digit'});
function gameDate(d) {
  const m = /^(\d+)-(\d+)-(\d+)$/.exec(d || '');
  return !m ? '–' : LANG === 'cs' ? `${+m[3]}. ${+m[2]}. ${+m[1]}` : `${+m[3]} ${['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'][m[2] - 1]} ${+m[1]}`;
}
function duration(sec) {
  const d = Math.floor(sec / 86400), hr = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  return d ? `${d} d ${hr} h` : hr ? `${hr} h ${m} min` : `${m} min`;
}
const total = (a) => a.reduce((x, y) => x + y, 0);
const companyById = (id) => S.companies.find((c) => c.id === id);
const livery = (c) => h('i', {class: 'livery', style: {background: c ? LIVERY[c.colour] || '#888' : 'transparent'}});
const companyName = (id) => (id === 255 ? t('spectator') : (companyById(id) || {}).name || (id ? `${t('company')} ${id}` : ''));
const companyTag = (id) => h('span', {class: 'co'}, companyById(id) ? livery(companyById(id)) : null, companyName(id));

function toast(text, bad) {
  const e = h('div', {class: 'toast' + (bad ? ' bad' : '')}, text);
  $('toasts').append(e);
  setTimeout(() => e.remove(), bad ? 9000 : 3500);
}
class ApiError extends Error {}
function errorText(d) {
  // Reasons of the game itself, such as ERR_AREA_NOT_CLEAR.
  if (d.error === 'bak_field') return t('e_bak_field', t('bf_' + d.detail));
  if (d.error === 'refused' && /^ERR_/.test(d.detail || '')) return t(TEXT['g_' + d.detail] ? 'g_' + d.detail : 'g_ERR_UNKNOWN') + (TEXT['g_' + d.detail] ? '' : ` (${d.detail})`);
  return (TEXT['e_' + d.error] ? t('e_' + d.error) : d.error) + (d.detail ? ' ' + d.detail.replace(/\b(?:bak|gup)_\w+/g, (c) => (TEXT['e_' + c] ? t('e_' + c) : c)) : ''); // a detail may name another reason
}
async function api(path, body, opt) {
  let r, d = null;
  try {
    r = await fetch('api/' + path, body === undefined ? opt : {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)});
    d = await r.json();
  } catch (e) { if (!r || r.ok) throw new ApiError(t('e_network')); d = {error: 'network'}; }
  if (r.ok) return d;
  if (r.status === 401 && S.me) { S.me = null; closeSocket(); S.live = 'off'; draw(); }
  const err = new ApiError(errorText(d)); err.code = d.error;
  throw err;
}
const report = (e) => { if (!(e instanceof ApiError)) console.error(e); toast(e.message, true); };
/** Runs an action with a button that is disabled meanwhile. */
function act(fn, done) {
  return async (ev) => {
    const b = ev && ev.currentTarget && ev.currentTarget.tagName === 'BUTTON' ? ev.currentTarget : null;
    if (ev) ev.preventDefault();
    if (b) b.disabled = true;
    try { await fn(ev); if (done) toast(typeof done === 'function' ? done() : t(done)); } catch (e) { report(e); } finally { if (b) b.disabled = false; }
  };
}
function ask({title, help, ok, bad, fields, check, wide, first: focus}) {
  return new Promise((resolve) => {
    // A question may be asked over another dialog.
    const own = $('dialog').open, d = own ? h('dialog') : $('dialog'), id = own ? 'dialog-title-2' : 'dialog-title';
    if (own) document.body.append(d);
    let result = null;
    const problem = h('div', {class: 'note bad', role: 'alert', hidden: true});
    const form = h('form', {method: 'dialog', onsubmit: (e) => {
      const data = Object.fromEntries(new FormData(form)), wrong = check && check(data);
      if (wrong) { e.preventDefault(); problem.textContent = wrong; problem.hidden = false; return; }
      result = data;
    }}, h('h2', {id}, title), help && h('p', {class: 'soft'}, help), problem, fields,
      h('div', {class: 'row'}, h('button', {class: 'btn', type: 'button', onclick: () => d.close()}, t('cancel')), h('button', {class: 'btn go' + (bad ? ' bad' : '')}, ok)));
    d.className = wide ? 'wide' : '';
    d.replaceChildren(form);
    d.setAttribute('aria-labelledby', id);
    d.onclose = () => { d.onclose = null; d.replaceChildren(); if (own) d.remove(); resolve(result); };
    d.showModal();
    const first = form.querySelector(focus || 'input:not([type=checkbox]):not([type=radio]),select,textarea'); if (first) first.focus();
  });
}

/* ---- popup menus ---- */
let closePopup = null;
/** Items: a text is a heading, null a line, false nothing, otherwise [label, action, style, disabled]. */
function popup(ev, items) {
  if (closePopup) closePopup();
  const last = document.activeElement, at = ev && ev.clientX !== undefined && (ev.clientX || ev.clientY) ? [ev.clientX, ev.clientY] : (() => { const r = (last || document.body).getBoundingClientRect(); return [r.left, r.bottom]; })();
  const run = (fn) => { close(); act(() => fn({clientX: at[0], clientY: at[1]}))(); };
  const menu = h('div', {class: 'popup', role: 'menu', tabindex: '-1', oncontextmenu: (e) => e.preventDefault()}, items.filter((i) => i !== false).map((i) => (i === null ? h('hr') : typeof i === 'string' ? h('div', {class: 'name'}, i) : h('button', {type: 'button', role: 'menuitem', class: i[2] || null, disabled: !!i[3], onclick: () => run(i[1])}, i[0]))));
  const outside = (e) => { if (!menu.contains(e.target)) close(); };
  const keys = (e) => {
    const all = [...menu.querySelectorAll('button:not(:disabled)')], n = all.indexOf(document.activeElement);
    const to = {ArrowDown: n + 1, ArrowUp: n < 0 ? -1 : n - 1, Home: 0, End: -1}[e.key];
    if (to !== undefined) { e.preventDefault(); e.stopPropagation(); (all.at(to >= all.length ? 0 : to) || menu).focus(); } else if (e.key === 'Escape' || e.key === 'Tab') { e.preventDefault(); e.stopPropagation(); close(); if (last && last.isConnected) last.focus({preventScroll: true}); }
  };
  function close() { menu.remove(); document.removeEventListener('pointerdown', outside, true); document.removeEventListener('keydown', keys, true); window.removeEventListener('blur', close); window.removeEventListener('resize', close); if (closePopup === close) closePopup = null; }
  closePopup = close;
  document.body.append(menu);
  menu.style.left = Math.max(4, Math.min(at[0], innerWidth - menu.offsetWidth - 4)) + 'px';
  menu.style.top = Math.max(4, at[1] + menu.offsetHeight > innerHeight - 4 ? Math.max(4, Math.min(at[1], innerHeight - 4) - menu.offsetHeight) : at[1]) + 'px';
  menu.focus({preventScroll: true});
  document.addEventListener('pointerdown', outside, true); document.addEventListener('keydown', keys, true);
  window.addEventListener('blur', close); window.addEventListener('resize', close);
}
const contextMenu = (items) => (e) => { if (e.shiftKey) return; e.preventDefault(); e.stopPropagation(); popup({clientX: e.clientX, clientY: e.clientY}, items()); };
const more = (items, focus) => h('button', {class: 'icon more', type: 'button', title: t('operations'), 'aria-label': t('operations'), 'aria-haspopup': 'menu', 'data-focus': focus, onclick: (e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); popup({clientX: r.left, clientY: r.bottom + 2}, items()); }}, icon('more'));
async function copyText(text) { try { await navigator.clipboard.writeText(text); toast(t('copied')); } catch (e) { await ask({title: t('copy'), ok: t('ok'), fields: h('input', {value: text, readOnly: true})}); } }

/* ---- hidden values ---- */
function passwordField(name, label, props) {
  const i = h('input', {name, type: 'password', autocomplete: 'off', ...props});
  const b = h('button', {class: 'icon', type: 'button', title: t('show_value'), 'aria-label': t('show_value'), 'aria-pressed': 'false', onclick: () => { const on = i.type === 'password'; i.type = on ? 'text' : 'password'; b.replaceChildren(icon(on ? 'eyeoff' : 'eye')); b.setAttribute('aria-pressed', String(on)); i.focus(); }}, icon('eye'));
  return h('label', {class: 'field'}, t(label), h('span', {class: 'secret'}, i, b));
}
const samePasswords = (d) => (d.repeat === (d.new === undefined ? d.password : d.new) ? null : t('e_passwords_differ'));
/** A stored value behind an eye; get() may load it from the server. */
function secretText(key, get) {
  const out = h('code', {class: 'hidden-value'}), b = h('button', {class: 'icon', type: 'button', 'data-focus': 'eye-' + key});
  const show = () => { const v = S.shown[key], on = v !== undefined; out.textContent = on ? v || t('not_set') : '••••••••'; b.replaceChildren(icon(on ? 'eyeoff' : 'eye')); b.title = t(on ? 'hide_value' : 'show_value'); b.setAttribute('aria-label', b.title); b.setAttribute('aria-pressed', String(on)); };
  b.onclick = async () => { try { if (S.shown[key] !== undefined) delete S.shown[key]; else { S.shown[key] = await get(); setTimeout(() => { delete S.shown[key]; if (out.isConnected) show(); }, 60000); } show(); } catch (e) { report(e); } };
  show();
  return h('span', {class: 'secret grow'}, out, b, copyButton(async () => { const v = S.shown[key] !== undefined ? S.shown[key] : await get(); if (!v) throw new ApiError(t('nothing_to_copy')); return v; }, 'copy-' + key));
}
function copyButton(get, focus, label = 'copy') {
  return h('button', {class: 'icon', type: 'button', title: t(label), 'aria-label': t(label), 'data-focus': focus, onclick: (e) => { e.stopPropagation(); act(async () => copyText(await get()))(); }}, icon('copy'));
}
/** A public key: shortened until its eye is clicked, always copied in full. */
const fullKeys = new Set();
function keyText(key, id) {
  if (!key) return h('span', {class: 'soft'}, '–');
  const full = fullKeys.has(id), label = t(full ? 'key_short' : 'key_full');
  return h('span', {class: 'secret key'}, h('code', {class: 'hidden-value'}, full ? key : key.slice(0, 16) + '…'),
    h('button', {class: 'icon', type: 'button', title: label, 'aria-label': label, 'aria-pressed': String(full), 'data-focus': 'kf' + id, onclick: () => { if (!fullKeys.delete(id)) fullKeys.add(id); drawView(); }}, icon(full ? 'eyeoff' : 'eye')),
    copyButton(() => key, 'kc' + id, 'copy_key'));
}
async function changeSecret(name, label) {
  const r = await ask({title: t(label), help: t('game_password_help'), ok: t('save'), check: samePasswords, fields: [passwordField('password', 'new_password', {maxlength: '32'}), passwordField('repeat', 'repeat_password', {maxlength: '32'})]});
  if (!r) return;
  await api('secret', {name, value: r.password, repeat: r.repeat}); delete S.shown['game-' + name];
  toast(t('password_saved')); if (S.view === 'settings') await loadView();
}
const gameSecret = (name, label, fixed) => [secretText('game-' + name, async () => (await api('secret?name=' + name)).value), fixed ? null : button(t('change'), act(() => changeSecret(name, label)), 'small', {'data-focus': 'chg-' + name})];

/** A sortable table. Columns: [key, label, text|num|node, value, show]. */
function dataTable(id, rows, cols, items, none) {
  if (!rows.length) return h('div', {class: 'empty'}, t(none));
  const [key, dir] = S.sorts[id] || [cols[0][0], 1], col = cols.find((c) => c[0] === key) || cols[0], limit = S.shown['rows-' + id] || 150;
  const list = [...rows].sort((a, b) => { const x = col[3](a), y = col[3](b); return (typeof x === 'string' ? x.localeCompare(y, locale(), {numeric: true}) : x - y) * dir; });
  return h('div', {}, h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, cols.map(([k, label, kind]) => h('th', {class: kind === 'num' ? 'num' : null, 'aria-sort': k === key ? (dir > 0 ? 'ascending' : 'descending') : null}, h('button', {type: 'button', 'data-on': k === key ? '1' : null, 'data-focus': id + k, onclick: () => { S.sorts[id] = [k, k === key ? -dir : kind === 'num' ? -1 : 1]; drawView(); }}, t(label)))), h('th', {}, h('span', {class: 'sr'}, t('action'))))),
    h('tbody', {}, list.slice(0, limit).map((o) => h('tr', {'data-pick': '1', oncontextmenu: contextMenu(() => items(o)), onclick: (e) => { if (!e.target.closest('button')) popup(e, items(o)); }}, cols.map(([, , kind, get, show]) => h('td', {class: kind === 'num' ? 'num' : null}, show ? show(kind === 'node' ? o : get(o)) : get(o))), h('td', {class: 'num'}, more(() => items(o), id + 'm' + o.i))))))),
  list.length > limit ? h('div', {class: 'empty'}, button(t('show_all', num(list.length)), () => { S.shown['rows-' + id] = 1e9; drawView(); }, 'small')) : null);
}
const plainText = (s) => s.toLowerCase().normalize('NFD').replace(/\p{M}/gu, '');
const button = (label, onclick, cls, more) => h('button', {class: 'btn ' + (cls || ''), type: 'button', onclick, ...more}, label);
const segment = (value, items, pick) => h('div', {class: 'seg plain'}, items.map(([v, label]) => h('button', {type: 'button', 'aria-pressed': String(v === value), onclick: () => pick(v)}, label)));
const header = (title, ...kids) => h('div', {class: 'head'}, h('h1', {class: 'grow'}, title), kids);
const draft = (key, props) => h('input', {type: 'text', value: S.drafts[key] || '', oninput: (e) => { S.drafts[key] = e.target.value; }, ...props});

/* ---- live connection ---- */
let socket = null, retry = 0;
function closeSocket() { if (socket) { socket.onclose = null; socket.close(); socket = null; } }
function openSocket() {
  closeSocket();
  const ws = socket = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/ws/events');
  ws.onopen = () => { if (retry) loadChat().then(() => { if (['chat', 'quick'].includes(S.view)) refreshView(); }).catch(() => {}); retry = 0; if (!S.online) { S.online = true; draw(); } };
  ws.onmessage = (m) => { const e = JSON.parse(m.data); (EVENTS[e.type] || (() => {}))(e.data); };
  ws.onclose = async () => {
    if (!S.me) return;
    S.online = false; refreshTop();
    await new Promise((r) => setTimeout(r, Math.min(1000 * 2 ** retry++, 15000)));
    if (!S.me || socket !== ws) return;
    try { if ((await api('me')).version !== S.me.version) { location.reload(); return; } } catch (e) { /* signed out is handled by api() */ }
    if (S.me) openSocket();
  };
}
/** What the pages show of the running game. The date is in the top bar only, and times like "5 min ago" need a new look once a minute. */
function shownState() {
  const firms = S.view === 'players' ? S.companies.map((c) => [c.id, c.name, c.colour]) : S.companies;
  return JSON.stringify([S.view, LANG, {...S.game, date: null}, S.clients, firms, Math.floor(Date.now() / 60000)]);
}
let drawnState = '';
const EVENTS = {
  rules() { if (S.view === 'rules') loadRules().then(() => { if (S.view === 'rules' && !document.querySelector('dialog[open]')) refreshView(); }).catch(() => {}); },
  messages() { if (S.view === 'messages') loadMessages().then(() => { if (S.view === 'messages' && !S.tpl && !document.querySelector('dialog[open]')) refreshView(); }).catch(() => {}); },
  backups() { loadBackups().then(() => { if (S.view === 'backups') refreshView(); }).catch(() => {}); },
  countries() { COUNTRIES.clear(); if (S.view === 'players') loadPlayers().then(refreshView).catch(() => {}); },
  updates() { loadUpdate().then(() => { if (S.view === 'updates') refreshView(); }).catch(() => {}); },
  state(d) {
    const keys = (l) => l.map((c) => c.id + c.key).join(), other = keys(S.clients) !== keys(d.clients);
    if (other) peopleChanged();
    const was = S.game.connected, editing = S.game.script, styled = S.game.styled, able = S.game.powers;
    S.game = d.game; S.clients = d.clients; S.companies = d.companies;
    refreshTop(); if (S.view === 'live' || S.over) drawLiveBar();
    if (was !== S.game.connected) { loadView().catch(() => {}); drawView(); return; }
    if (S.view === 'companies' && !S.pick && S.companies.length) loadView().catch(() => {});
    const shown = shownState(); // drawing the same again would only make the page flicker
    if (['overview', 'quick', 'players', 'companies'].includes(S.view) ? shown !== drawnState : editing !== S.game.script || styled !== S.game.styled || able !== S.game.powers) { if (refreshView()) drawnState = shown; }
    if (editing !== S.game.script && S.game.script) loadView().catch(() => {});
  },
  chat(m) {
    if (m.kind === 'join') liveJoined(m.author);
    peopleChanged();
    S.chat.push(m);
    if (S.view === 'chat' || S.view === 'quick') appendChat(m);
    else if (['chat', 'team', 'private'].includes(m.kind)) { S.unread++; refreshTop(); }
  },
  console(l) {
    pushConsole((l.origin && l.origin !== 'console' ? `[${l.origin}] ` : '') + l.text);
  },
  setting() { if (S.view === 'settings' && !document.activeElement.closest('.opt')) loadSettings().then(drawView).catch(() => {}); }
};
function pushConsole(text, cls) {
  S.console.push([text, cls]);
  if (S.console.length > 1000) S.console.shift();
  const box = $('console-lines');
  if (box) { const end = box.scrollTop + box.clientHeight > box.scrollHeight - 30; box.append(h('div', {class: cls}, text)); if (end) box.scrollTop = box.scrollHeight; }
}

/* ---- frame ---- */
async function setLang(l) {
  LANG = l;
  document.documentElement.lang = l;
  try { localStorage.setItem('lang', l); } catch (e) { /* optional */ }
  draw();
  if (S.me) { S.me.lang = l; api('profile', {lang: l}).catch(() => {}); }
}
const langSwitch = () => h('div', {class: 'seg', role: 'group', 'aria-label': t('language')}, [['en', 'EN', 'English'], ['cs', 'CZ', 'Čeština']].map(([v, l, full]) => h('button', {type: 'button', title: full, 'aria-label': full, 'aria-pressed': String(LANG === v), onclick: () => setLang(v)}, l)));
function toggleTheme() {
  const r = document.documentElement;
  r.dataset.theme = r.dataset.theme === 'dark' ? 'light' : 'dark';
  try { localStorage.setItem('theme', r.dataset.theme); } catch (e) { /* optional */ }
  if (S.view === 'companies') refreshView();
}
const togglePause = act(async () => { const on = !S.game.paused; await api('action', {action: on ? 'pause' : 'unpause'}); S.game.paused = on; refreshTop(); if (['overview', 'quick'].includes(S.view)) refreshView(); });
const pauseButton = (cls) => button([icon(S.game.paused ? 'play' : 'pause'), h('span', {}, t(S.game.paused ? 'unpause' : 'pause'))], togglePause, 'with-icon ' + (S.game.paused ? 'amber ' : '') + (cls || ''), {'data-focus': 'pause' + (cls || ''), 'aria-label': t(S.game.paused ? 'unpause' : 'pause')});
function go(view) {
  if (S.over && view === 'live') { closePanel(); return; }
  S.view = view;
  if (view === 'chat' || view === 'quick') S.unread = 0;
  if (S.over) { S.panelView = view; refreshTop(); drawView(); loadView().catch(report); return; }
  if (location.hash !== '#' + view) history.pushState(null, '', '#' + view);
  const f = document.querySelector('.frame'); if (f) f.classList.remove('open');
  refreshTop(); drawView();
  loadView().catch(report);
}
function draw() {
  const live = $('live');
  if (!S.me) { $('app').replaceChildren(loginPage()); return; }
  if ($('main')) {
    // Only texts change here; the running live game must survive a language switch.
    refreshTop(); drawView(); if (live) drawLiveBar();
    return;
  }
  $('app').replaceChildren(h('div', {class: 'frame'}, h('header', {class: 'top', id: 'top'}), h('nav', {id: 'nav'}), h('main', {id: 'main'}, h('div', {id: 'live', hidden: true}), panelParts())));
  refreshTop(); drawView();
}
const navBadges = () => ({chat: S.unread, players: S.clients.length, updates: updatesFound(), mods: modUpdatesFound().length, backups: S.backups && S.backups.problem ? '!' : 0});
let topKey = '';
function refreshTop() {
  const top = $('top');
  if (!top) return;
  const g = S.game, state = !S.online || !g.connected ? ['off', 'offline'] : g.paused ? ['paused', 'paused'] : ['', 'running'];
  const key = JSON.stringify([LANG, state, g.server, S.view, S.unread, S.clients.length, updatesFound(), !!(S.backups && S.backups.problem), !!S.over]);
  if (key === topKey && top.firstChild) { for (const id of ['clock', 'panel-clock']) if ($(id)) $(id).textContent = gameDate(g.date); return; }
  topKey = key;
  top.replaceChildren(...[
    h('button', {class: 'icon menu', type: 'button', 'aria-label': t('menu'), onclick: () => document.querySelector('.frame').classList.toggle('open')}, icon('menu')),
    h('div', {class: 'brand'}, h('img', {src: 'favicon.svg', alt: ''}), h('span', {}, 'OpenTTDAdmin')),
    h('div', {class: 'server grow'}, g.server || ''),
    g.connected && S.online ? pauseButton('top-pause') : null,
    h('div', {class: 'lamp ' + state[0], title: t(state[1])}, h('i'), h('span', {}, t(state[1]))),
    h('div', {class: 'clock', id: 'clock'}, gameDate(g.date)),
    langSwitch(),
    h('button', {class: 'icon', type: 'button', title: t('theme'), 'aria-label': t('theme'), onclick: toggleTheme}, icon('theme')),
    h('button', {class: 'icon', type: 'button', title: `${t('logout')} (${S.me.name})`, 'aria-label': t('logout'), onclick: async () => { try { await api('logout', {}); } catch (e) { /* the session is dropped anyway */ } closeSocket(); location.reload(); }}, icon('out'))].filter(Boolean));
  const badge = navBadges(), here = S.over ? 'live' : S.view;
  $('nav').replaceChildren(...VIEWS.map((v) => h('button', {type: 'button', 'aria-current': here === v ? 'page' : null, onclick: () => { if (v !== 'live') S.over = false; go(v); }}, icon(v), t(v), badge[v] ? h('span', {class: 'badge'}, badge[v]) : null)));
  drawPanel();
}
const PAGES = {};
let pageCleanup = null;
function drawView() {
  const v = $('view');
  if (!v) return;
  drawPanel();
  const main = $('main'), at = scroller(), full = ['live', 'map'].includes(S.view), scroll = main.dataset.view === S.view ? at.scrollTop : 0;
  if (pageCleanup) { pageCleanup(); pageCleanup = null; }
  main.className = S.over || full ? 'full' : '';
  $('panel-body').className = S.over && full ? 'full' : '';
  main.dataset.view = S.view;
  $('live').hidden = S.view !== 'live' && !S.over;
  if (S.over) drawLive();
  if (S.view === 'live') { v.replaceChildren(); drawLive(); } else {
    let page;
    try { page = [PAGES[S.view]()].flat().filter(Boolean); } catch (e) { console.error(e); page = [header(t(S.view)), h('div', {class: 'note bad'}, t('page_failed') + ' ' + e.message)]; }
    const list = $('people-list'), listAt = list ? list.scrollTop : 0;
    v.replaceChildren(...page);
    if (listAt && $('people-list')) $('people-list').scrollTop = listAt; // at once, so that the list never jumps
  }
  at.scrollTop = scroll;
}
/** Redraws live data unless the user is just typing or choosing something. */
function refreshView() {
  const a = document.activeElement;
  if (a && $('view') && $('view').contains(a) && ['INPUT', 'SELECT', 'TEXTAREA'].includes(a.tagName)) return false;
  if (document.querySelector('.chart:hover')) return false; // keep the tooltip readable
  const mark = a && a.dataset ? a.dataset.focus : null;
  drawView();
  if (mark) { const n = document.querySelector(`[data-focus="${CSS.escape(mark)}"]`); if (n) n.focus({preventScroll: true}); }
  return true;
}
async function loadView() {
  const v = S.view, need = {
    overview: async () => { S.service = await api('service'); }, companies: loadCompanies, world: loadWorld,
    players: loadPlayers, settings: loadSettings, chat: loadChat,
    live: async () => { await loadUpdate(); if (S.view === 'live') drawLive(); },
    quick: loadChat, saves: async () => { S.saves = await api('saves'); }, admins: async () => { S.admins = await api('admins'); }, records: loadRecords, updates: async () => { await loadUpdate(); loadPictures().then(() => { if (S.view === 'updates') refreshView(); }); }, backups: loadBackups, status: loadStatus, messages: loadMessages, rules: async () => { await loadRules(); loadSettings().then(() => { if (S.view === 'rules' && !document.querySelector('dialog[open]')) refreshView(); }).catch(() => {}); }, mods: loadMods
  }[v];
  if (!need) return;
  await need();
  if (S.view === v) refreshView();
}
const offlineNote = () => (S.game.connected ? null : S.game.missing ? h('div', {class: 'note row', style: {marginBottom: '18px'}}, h('span', {class: 'grow'}, t('gin_missing')), S.view === 'updates' ? null : button(t('gin_go'), () => go('updates'), 'go', {'data-focus': 'gin-go'})) : h('div', {class: 'note', style: {marginBottom: '18px'}}, S.online ? t('offline_help') + (S.game.error ? ` (${S.game.error})` : '') : t('reconnecting')));

/* ---- sign in ---- */
function loginPage() {
  const err = h('div', {class: 'note bad', role: 'alert', hidden: true});
  const form = h('form', {onsubmit: async (e) => {
    e.preventDefault();
    const b = form.querySelector('.go'); b.disabled = true; err.hidden = true;
    try { const lang = LANG; await api('login', Object.fromEntries(new FormData(form))); await start(); if (LANG !== lang) setLang(lang); } catch (x) { err.textContent = x.message; err.hidden = false; form.password.value = ''; form.password.focus(); } finally { b.disabled = false; }
  }}, h('h1', {}, 'OpenTTDAdmin'), err,
    h('label', {class: 'field'}, t('user_name'), h('input', {name: 'name', autocomplete: 'username', autocapitalize: 'none', required: true, autofocus: true, value: S.drafts.user || '', oninput: (e) => { S.drafts.user = e.target.value; }})),
    passwordField('password', 'password', {autocomplete: 'current-password', required: true}),
    h('button', {class: 'btn go'}, t('sign_in')));
  return h('div', {class: 'login'}, h('div', {class: 'art', 'aria-hidden': 'true'}, railArt()), h('div', {class: 'side'}, langSwitch(), form));
}
/** A track plan in the colours of the companies, like the overview map of the game. */
function railArt() {
  const s = svg('svg', {viewBox: '0 0 900 900', preserveAspectRatio: 'xMidYMid slice'});
  const lines = [['M-20 210H250l130 130V620l140 140H920', 12], ['M-20 250H234l106 106V636l164 164H920', 12], ['M150-20V140l210 210H640l120-120V-20', 5], ['M-20 560H170l200-200H920', 8], ['M560 920V700l110-110H920', 11], ['M-20 760H110l90-90V470l250-250H920', 1], ['M700 920V480L520 300V-20', 2]];
  for (const [d, c] of lines) s.append(svg('path', {d, fill: 'none', stroke: LIVERY[c], 'stroke-width': 9, 'stroke-linejoin': 'round'}));
  for (const [x, y] of [[250, 210], [380, 480], [640, 350], [170, 560], [670, 590], [450, 220], [700, 700], [520, 760]]) s.append(svg('rect', {x: x - 13, y: y - 13, width: 26, height: 26, rx: 3, fill: '#eef5f0', stroke: '#103529', 'stroke-width': 5}));
  return s;
}

/* ---- overview ---- */
async function service(action) {
  if (action !== 'start' && !await ask({title: t(action + '_ask'), help: t(action + '_help'), ok: t(action), bad: action === 'stop'})) return;
  S.busy = true; drawView();
  try { await api('service', {action}); toast(t('done_' + action)); } finally { S.busy = false; S.service = await api('service').catch(() => S.service); drawView(); }
}
PAGES.overview = () => {
  const g = S.game, s = S.service || {}, up = s.ActiveState === 'active';
  const fact = (k, v) => [h('dt', {}, t(k)), h('dd', {}, v)];
  return [header(t('overview')), offlineNote(), h('div', {class: 'split'},
    h('div', {class: 'stack'}, h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('companies')), h('span', {class: 'soft'}, `${S.companies.length} / 15`)), companyTable())),
    h('div', {class: 'stack'},
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('server'))), h('div', {class: 'pad stack', style: {gap: '14px'}},
        h('dl', {class: 'facts'}, fact('service_state', S.busy ? t('working') : TEXT[s.ActiveState] ? t(s.ActiveState) : '–'),
          up && +s.ActiveEnterTimestamp ? fact('uptime', duration(Date.now() / 1000 - s.ActiveEnterTimestamp)) : null, up && +s.MemoryCurrent ? fact('memory', bytes(+s.MemoryCurrent)) : null,
          g.connected ? [fact('version', g.version), fact('map_size', `${num(g.mapX)} × ${num(g.mapY)}`), fact('players_online', S.clients.length)] : null),
        g.missing ? null : h('div', {class: 'row'}, up ? [button(t('restart'), act(() => service('restart')), '', {disabled: S.busy, 'data-focus': 'restart'}), button(t('stop'), act(() => service('stop')), 'bad', {disabled: S.busy, 'data-focus': 'stop'})] : button(t('start'), act(() => service('start')), 'go', {disabled: S.busy || !S.service})),
        g.connected ? h('div', {class: 'row'}, pauseButton(), button(t('save_now'), act(saveNow), '', {'data-focus': 'savenow'})) : null)),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('connection'))), h('dl', {class: 'pad secrets'}, [['server', 'server_password'], ['console', 'console_password'], ['admin', 'admin_password', true], ['invite', 'invite_code', true]].map(([n, l, fixed]) => [h('dt', {}, t(l)), h('dd', {class: 'row'}, gameSecret(n, l, fixed))]))),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('players'))), S.clients.length ? h('div', {class: 'pad stack', style: {gap: '8px'}}, S.clients.map((c) => h('div', {class: 'row', oncontextmenu: contextMenu(() => playerItems(c))}, h('b', {class: 'grow'}, c.name), companyTag(c.company), more(() => playerItems(c), 'pm' + c.id)))) : h('div', {class: 'empty'}, t('no_players')))))];
};

function lineChart(pts, fmt) {
  const W = 760, H = 230, L = 74, R = 14, T = 12, B = 26;
  let lo = Math.min(...pts.map((p) => p[1])), hi = Math.max(...pts.map((p) => p[1]));
  const pad = (hi - lo) * 0.12 || Math.max(1, Math.abs(hi) * 0.02); lo -= pad; hi += pad;
  const raw = (hi - lo) / 4, mag = 10 ** Math.floor(Math.log10(raw)), step = [1, 2, 2.5, 5, 10].map((x) => x * mag).find((x) => x >= raw);
  const t0 = pts[0][0], t1 = pts[pts.length - 1][0], x = (v) => L + (W - L - R) * (v - t0) / (t1 - t0 || 1), y = (v) => T + (H - T - B) * (1 - (v - lo) / (hi - lo));
  const s = svg('svg', {viewBox: `0 0 ${W} ${H}`, role: 'img', 'aria-label': `${fmt(pts[0][1])} – ${fmt(pts[pts.length - 1][1])}`});
  const text = (px, py, anchor, v) => { const e = svg('text', {x: px, y: py, 'text-anchor': anchor}); e.textContent = v; s.append(e); };
  // Compact labels can repeat when a value barely changes; such ticks are shown in full.
  const ticks = []; for (let v = Math.ceil(lo / step) * step; v <= hi; v += step) ticks.push(v);
  const same = new Set(ticks.map(fmt)).size < ticks.length;
  for (const v of ticks) { s.append(svg('line', {class: 'grid', x1: L, x2: W - R, y1: y(v), y2: y(v)})); text(L - 8, y(v) + 4, 'end', same ? new Intl.NumberFormat(locale(), {notation: 'compact', maximumSignificantDigits: 6}).format(v) : fmt(v)); }
  const long = t1 - t0 > 36 * 36e5;
  for (let i = 0; i < 4; i++) { const v = t0 + (t1 - t0) * i / 3; text(x(v), H - 6, ['start', 'middle', 'middle', 'end'][i], long ? new Date(v).toLocaleDateString(locale(), {day: 'numeric', month: 'numeric'}) : clock(v)); }
  s.append(svg('path', {d: 'M' + pts.map((p) => `${x(p[0]).toFixed(1)} ${y(p[1]).toFixed(1)}`).join('L'), fill: 'none', stroke: 'var(--chart)', 'stroke-width': 2, 'stroke-linejoin': 'round', 'vector-effect': 'non-scaling-stroke'}));
  const line = svg('line', {y1: T, y2: H - B, stroke: 'var(--soft)', visibility: 'hidden'}), dot = svg('circle', {r: 5, fill: 'var(--chart)', stroke: 'var(--sheet)', 'stroke-width': 2, visibility: 'hidden'});
  s.append(line, dot);
  const tip = h('div', {class: 'tip', hidden: true}), box = h('div', {class: 'chart'}, s, tip);
  const hide = () => { tip.hidden = true; line.setAttribute('visibility', 'hidden'); dot.setAttribute('visibility', 'hidden'); };
  s.addEventListener('pointermove', (e) => {
    const m = s.getScreenCTM().inverse(), px = e.clientX * m.a + e.clientY * m.c + m.e;
    const p = pts.reduce((a, b) => (Math.abs(x(b[0]) - px) < Math.abs(x(a[0]) - px) ? b : a));
    for (const [k, v] of [['x1', x(p[0])], ['x2', x(p[0])], ['visibility', 'visible']]) line.setAttribute(k, v);
    for (const [k, v] of [['cx', x(p[0])], ['cy', y(p[1])], ['visibility', 'visible']]) dot.setAttribute(k, v);
    const c = s.getScreenCTM(), r = box.getBoundingClientRect(), left = x(p[0]) * c.a + c.e - r.left;
    tip.hidden = false; tip.textContent = `${when(p[0])}: ${fmt(p[1])}`;
    tip.style.left = Math.max(tip.offsetWidth / 2, Math.min(r.width - tip.offsetWidth / 2, left)) + 'px'; tip.style.top = y(p[1]) * c.d + c.f - r.top + 'px';
  });
  s.addEventListener('pointerleave', hide);
  return box;
}

/* ---- players ---- */
function companySelect(name, withSpectator) {
  return h('select', {name}, withSpectator ? h('option', {value: '255'}, t('spectator')) : null, S.companies.map((c) => h('option', {value: String(c.id)}, `${c.id}. ${c.name}`)));
}
const reasonField = () => h('label', {class: 'field'}, t('reason'), h('input', {name: 'text', maxlength: '150'}));
const players = {
  write: (c) => { S.chatTo = 'client:' + c.id; go('chat'); },
  async access(c) {
    const d = await api('access?client=' + c.id), had = new Set(d.companies);
    const r = await ask({title: t('access_title', c.name), help: t('access_help'), ok: t('save'), fields: h('div', {class: 'checks'}, S.companies.map((x) => h('label', {class: 'row'}, h('input', {type: 'checkbox', name: 'c' + x.id, checked: had.has(x.id)}), livery(x), h('span', {class: 'grow'}, `${x.id}. ${x.name}`), d.temporary.includes(x.id) ? h('span', {class: 'tag temporary'}, t('key_temporary')) : null)))});
    if (!r) return;
    const add = S.companies.filter((x) => r['c' + x.id] && !had.has(x.id)).map((x) => x.id), remove = S.companies.filter((x) => !r['c' + x.id] && had.has(x.id)).map((x) => x.id);
    if (add.length || remove.length) { await api('access', {key: d.key, add, remove}); toast(t('access_saved')); if (S.view === 'companies') await loadView(); }
  },
  async move(c) { const r = await ask({title: t('move_title', c.name), ok: t('move'), fields: h('label', {class: 'field'}, t('company'), companySelect('company', true))}); if (r) { await api('action', {action: 'move', client: c.id, company: +r.company}); toast(t('moved')); } },
  async rename(c) { const r = await ask({title: t('rename_title', c.name), ok: t('save'), fields: h('label', {class: 'field'}, t('name'), h('input', {name: 'text', value: c.name, maxlength: '24', required: true}))}); if (r) { await api('action', {action: 'rename', client: c.id, text: r.text}); toast(t('renamed')); } },
  async kick(c) { const r = await ask({title: t('kick_title', c.name), ok: t('kick'), bad: true, fields: reasonField()}); if (r) { await api('action', {action: 'kick', client: c.id, text: r.text}); toast(t('kicked')); } },
  async ban(c) { const r = await ask({title: t('ban_title', c.name), help: t('ban_help', c.ip), ok: t('ban'), bad: true, fields: reasonField()}); if (r) { await api('action', {action: 'ban', client: c.id, text: r.text}); toast(t('banned')); loadView().catch(report); } }
};
const playerItems = (c) => [c.name, [t('write'), () => players.write(c)], S.companies.length ? [t('access'), () => players.access(c)] : false, [t('move'), () => players.move(c)], [t('rename'), () => players.rename(c)],
  c.key ? [t('pl_open'), () => pickPerson(c.key)] : false,
  companyById(c.company) ? [t('open_company', companyName(c.company)), () => pickCompany(c.company)] : false, c.key ? [t('copy_key'), () => copyText(c.key)] : false, c.web ? false : [t('copy_address'), () => copyText(c.ip)], null, [t('kick'), () => players.kick(c), 'bad'], c.web ? false : [t('ban'), () => players.ban(c), 'bad']];

/* ---- chat ---- */
async function loadChat() { const d = await api('chat'), last = d.length ? d[0].id : 0; S.chat = d.slice().reverse().concat(S.chat.filter((m) => m.id > last)); S.chatEnd = d.length < 100; }
/** What happened to a player, in words. */
const toldTo = (m) => `${t('pl_server')} → ${m.author || (m.company ? companyName(m.company) : t('everyone'))}`;
function eventText(m) {
  if (m.kind === 'rename') return t('c_rename') + ': ' + m.text;
  if (m.kind === 'renamed') return t('c_renamed') + ': ' + m.text;
  if (m.kind === 'tagged') return t('c_tagged') + ': ' + m.text;
  if (m.kind === 'company') return t('c_company') + ' ' + (m.company ? companyName(m.company) : '');
  if (m.kind === 'command') return t('pl_command') + ' ' + m.text;
  if (m.kind === 'rule_ban') return m.text === '∞' ? t('c_ban_ever') : t('c_ban_until', when(m.text.replace(' ', 'T')));
  if (m.kind.startsWith('rule_')) { const [rule, count] = m.text.split(' '); return t(m.kind === 'rule_kick' ? 'c_rule_kick' : 'c_rule_warned', t('grn_' + rule)) + (count ? ' (' + count.replace('/', ' / ') + ')' : ''); }
  if (m.kind === 'leave' && m.text) return t('c_leave') + (TEXT['end_' + m.text] ? ': ' + t('end_' + m.text) : '');
  return t('c_' + m.kind) + (m.kind === 'money' && m.text ? ': ' + m.text : '');
}
function chatLine(m) {
  const event = ['join', 'leave', 'rename', 'renamed', 'tagged', 'spectate', 'company', 'newcompany', 'kicked', 'money', 'rule_warned', 'rule_kick', 'rule_ban', 'command', 'paused', 'unpaused'].includes(m.kind), told = ['answer', 'notice'].includes(m.kind);
  const today = new Date(m.time).toDateString() === new Date().toDateString();
  const tag = {private: 'c_private', admin_private: 'c_private', team: 'c_team', admin_company: 'c_team'}[m.kind];
  const who = S.clients.find((c) => c.name === m.author);
  return h('div', {oncontextmenu: contextMenu(() => (who ? [...playerItems(who), null] : [m.author]).concat([[t('copy_message'), () => copyText(m.text)]])), class: 'msg' + (event ? ' event' : told ? ' told' : '') + (m.kind.startsWith('rule_') ? ' trouble' : '') + (m.kind.startsWith('admin') ? ' mine' : '')}, h('time', {}, today ? clock(m.time) : when(m.time)),
    h('span', {}, h('b', {}, told ? toldTo(m) : m.author || t('pl_server')), ' ', tag ? [h('span', {class: 'tag'}, t(tag) + (m.kind === 'admin_company' || m.kind === 'team' ? ': ' + companyName(m.company) : '')), ' '] : null, event ? eventText(m) : m.text));
}
function appendChat(m) { const b = $('chat-lines'); if (!b) return; const e = b.querySelector('.empty'); if (e) e.remove(); const end = b.scrollTop + b.clientHeight > b.scrollHeight - 40; b.append(chatLine(m)); if (end) b.scrollTop = b.scrollHeight; }
const chatBox = () => {
  const [kind, id] = S.chatTo.split(':');
  if (kind === 'client' && !S.clients.some((c) => c.id === +id)) S.chatTo = 'all';
  const to = h('select', {'aria-label': t('to'), onchange: (e) => { S.chatTo = e.target.value; }}, h('option', {value: 'all'}, t('everyone')), S.clients.map((c) => h('option', {value: 'client:' + c.id}, c.name)), S.companies.filter((c) => S.clients.some((x) => x.company === c.id)).map((c) => h('option', {value: 'company:' + c.id}, `${t('company')}: ${c.name}`)));
  to.value = S.chatTo;
  const input = draft('chat', {placeholder: t('message'), 'aria-label': t('message'), maxlength: '300', autocomplete: 'off'});
  const box = h('div', {class: 'lines', id: 'chat-lines', tabindex: '0'}, S.chatEnd || !S.chat.length ? null : h('div', {}, button(t('older'), act(async () => { const old = await api('chat?before=' + S.chat[0].id); S.chatEnd = old.length < 100; S.chat = old.reverse().concat(S.chat); drawView(); $('chat-lines').scrollTop = 0; }), 'small')), S.chat.length ? S.chat.map(chatLine) : h('div', {class: 'empty'}, t('no_chat')));
  setTimeout(() => { box.scrollTop = box.scrollHeight; });
  return h('section', {class: 'sheet chat'}, box, h('form', {class: 'send', onsubmit: async (e) => {
    e.preventDefault(); const text = input.value.trim(); if (!text) return;
    const [target, n] = to.value.split(':');
    try { await api('chat', {target, id: +n || 0, text}); input.value = S.drafts.chat = ''; } catch (x) { report(x); }
    input.focus();
  }}, to, input, h('button', {class: 'btn go'}, t('send'))));
};
PAGES.chat = () => [header(t('chat')), offlineNote(), chatBox()];

/* ---- live game ---- */
const myClient = () => S.clients.find((c) => c.web && (c.name === S.me.name || c.name.startsWith(S.me.name + '#')));
const playBox = (id = 'play-as') => h(id === 'play-as' ? 'label' : 'div', {class: 'row nowrap'}, id === 'play-as' ? t('play_for') : null, h('select', {id, 'aria-label': t('play_for'), onchange: (e) => act(() => takeCompany(+e.target.value))()}, h('option', {value: '255'}, t('spectator')), S.companies.map((c) => h('option', {value: String(c.id), selected: (myClient() || {}).company === c.id}, `${c.id}. ${c.name}`))));
function drawLiveBar() {
  const bar = $('live-bar'); if (!bar || bar.contains(document.activeElement)) return;
  const me = myClient();
  bar.replaceChildren(h('h2', {}, t('live')), liveOdd() ? h('span', {class: 'grow row live-odd'}, h('span', {}, t('live_odd', S.update.client.version, S.update.game.version)), button(t('live_fix'), () => go('updates'), 'small')) : h('span', {class: 'soft grow'}, t('live_hint')), button([icon('admins'), h('span', {}, t('pn_title'))], togglePanel, 'small with-icon ' + (S.over ? '' : 'go'), {title: 'Alt+Q', 'aria-pressed': String(!!S.over)}), me ? playBox() : '', button(t('live_message'), act(liveMessage), 'small'), button(t('live_reload'), () => { S.live = 'on'; $('live').replaceChildren(); drawLive(); }, 'small'), button(t('fullscreen'), toggleFull, 'small'), button(t('live_close'), () => { S.live = 'off'; $('live').replaceChildren(); drawLive(); }, 'small'));
  if (me) $('play-as').value = String(me.company);
  if (S.over) sizePanel();
}
function drawLive() {
  const box = $('live');
  if (S.live === 'on') {
    if (!$('stage') || !$('stage').querySelector('iframe')) {
      const frame = h('iframe', {src: `game/?name=${encodeURIComponent(S.me.name)}&lang=${LANG}`, title: t('live'), allow: 'fullscreen; autoplay'});
      frame.addEventListener('load', () => { watchKeys(frame.contentWindow); if (!S.over) frame.contentWindow.focus(); });
      box.replaceChildren(h('div', {class: 'bar', id: 'live-bar'}), h('div', {class: 'stage', id: 'stage'}, frame));
    }
    drawLiveBar();
  } else {
    box.replaceChildren(h('div', {class: 'stage', id: 'stage'}, h('div', {class: 'gate'}, h('h1', {}, t('live_title')), h('p', {}, t(S.game.connected ? 'live_help' : 'e_offline')), liveOdd() ? h('p', {class: 'live-odd'}, h('span', {}, t('live_odd', S.update.client.version, S.update.game.version)), ' ', button(t('live_fix'), () => go('updates'), 'small')) : '', button(t('live_start'), () => { S.live = 'on'; drawLive(); }, 'go', {disabled: !S.game.connected}))));
  }
}
async function takeCompany(id) {
  const me = myClient(); if (!me) return;
  await api('action', {action: 'move', client: me.id, company: id});
  toast(t(id === 255 ? 'now_watching' : 'now_playing', companyName(id)));
}
/** Opens the live game and takes the company over as if this administrator played it. */
async function playAs(id) {
  if (S.view !== 'live' && !S.over) go('live');
  if (S.live === 'on' && S.joined && myClient()) { await takeCompany(id); return; }
  S.playAs = id; toast(t('play_wait'));
  if (S.live !== 'on') { S.live = 'on'; S.joined = false; drawLive(); }
}
/** The game in the browser connects only to a server of its own version. */
function liveOdd() { const u = S.update; return !!(u && u.game.version && u.client.version !== u.game.version); }
function liveJoined(name) {
  if (S.live !== 'on' || !(name === S.me.name || name.startsWith(S.me.name + '#'))) return;
  S.joined = true;
  if (S.playAs) { const id = S.playAs; S.playAs = null; setTimeout(() => takeCompany(id).catch(report), 700); }
  if (S.goLive) { const at = S.goLive; S.goLive = null; setTimeout(() => liveGoto(...at), 1500); }
}
function liveGoto(x, y) { const f = document.querySelector('#stage iframe'); try { f.contentWindow.openttd_goto(x, y); } catch (e) { /* the game is still loading */ } }
/** Shows a tile in the live game. */
function liveShow(x, y) {
  if (S.over && $('panel').offsetWidth > $('main').clientWidth - 200) closePanel(); // nothing of the game would be seen
  if (S.view !== 'live' && !S.over) go('live');
  if (S.live === 'on' && S.joined) { liveGoto(x, y); return; }
  S.goLive = [x, y];
  if (S.live !== 'on') { S.live = 'on'; S.joined = false; drawLive(); }
}

/* ---- settings ---- */
async function loadSettings() {
  if (!S.meta) S.meta = await (await fetch('settings.json')).json();
  S.settings = S.game.connected ? await api('settings') : null;
}
const tr = (e, k) => (LANG === 'cs' ? e[k + 'Cs'] : e[k + 'En']);
const settingTitle = (e) => e[LANG] || e.en || e.name.split('.').slice(1).join('.').replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase());
function settingVisible(e) {
  if (e.client || HIDDEN_GROUPS.has(e.group)) return false;
  if (S.target === 'next' ? e.scope !== 'game' : e.newgame) return false;
  return true;
}
function showValue(e, v) {
  if (e.type === 'bool') return t(v === 'true' || +v === 1 ? 'on' : 'off');
  const o = e.options && e.options.find((x, i) => x[0] === +v || (e.names && e.names[i] === v));
  if (o) return LANG === 'cs' ? o[2] : o[1];
  if (e.type === 'enum') return (e.names || [])[v] || v;
  if (+v === 0 && e.zeroEn) return tr(e, 'zero');
  const u = tr(e, 'unit'); return u && u.includes('%') ? u.replace('%', num(+v)) : num(+v);
}
function control(e, value, target = S.target) {
  const off = !!e.locked && target === 'current';
  const put = async (v, el) => {
    if (el) el.disabled = true;
    try { await api('settings', {name: e.name, value: String(v), target}); toast(t('saved_setting')); } catch (x) { report(x); }
    await loadSettings().catch(report); drawView();
  };
  const label = settingTitle(e);
  if (e.type === 'bool') return h('span', {class: 'switch'}, h('input', {type: 'checkbox', checked: value === 'true', disabled: off, 'aria-label': label, onchange: (x) => put(x.target.checked, x.target)}), h('span'));
  if (e.type === 'enum' || e.options) {
    const items = e.options ? e.options.map((o, i) => [e.names ? e.names[i] : String(o[0]), LANG === 'cs' ? o[2] : o[1]]) : (e.names || []).map((n) => [n, n]);
    if (!items.some((i) => i[0] === value)) items.push([value, value]);
    const s = h('select', {disabled: off, 'aria-label': label, onchange: (x) => put(x.target.value, x.target)}, items.map(([v, l]) => h('option', {value: v}, l)));
    s.value = value; return s;
  }
  if (e.name === 'network.server_password') return h('div', {class: 'row'}, gameSecret('server', 'server_password'));
  const b = h('button', {class: 'btn go small', hidden: true}, t('save'));
  const i = h('input', {type: e.type === 'int' ? 'number' : 'text', value, min: e.type === 'int' ? String(e.min) : null, max: e.type === 'int' ? String(e.max) : null, disabled: off, 'aria-label': label, maxlength: '200', oninput: () => { b.hidden = i.value === value; }});
  return h('form', {class: 'row', onsubmit: (x) => { x.preventDefault(); put(i.value, b); }}, b, i);
}
function option(e, target = S.target) {
  const vals = target === 'next' ? S.settings.next : S.settings.current, v = vals[e.name];
  const u = tr(e, 'unit');
  const info = [];
  if (e.type === 'int' && !e.options) { if (u && u !== '%' && u.includes('%')) info.push(showValue(e, v)); info.push(t('range', num(e.min), num(e.max))); }
  if (e.def !== undefined) info.push(t('default_value', showValue(e, e.def)));
  const stored = target === 'current' && S.settings.managed.includes(e.name);
  return h('div', {class: 'opt'}, h('div', {class: 'what'}, h('div', {}, settingTitle(e), ' ', stored ? h('button', {class: 'tag', type: 'button', title: t('stored_help'), style: {background: 'none', cursor: 'pointer'}, onclick: act(async () => { await api('settings', {name: e.name, target: 'release'}); await loadSettings(); drawView(); }, 'released')}, t('stored')) : null),
    tr(e, 'help') ? h('div', {class: 'help'}, tr(e, 'help')) : null, h('div', {class: 'help'}, h('code', {}, e.name), info.length ? ' ' + info.join('; ') : ''), e.locked && target === 'current' ? h('div', {class: 'help'}, t('locked')) : null),
  h('div', {class: 'ctl'}, control(e, v, target)));
}
/** One broken entry must never take the whole page down. */
const safeOption = (e, target = S.target) => { try { return option(e, target); } catch (x) { console.error(e.name, x); return h('div', {class: 'opt'}, h('div', {class: 'what'}, settingTitle(e), h('div', {class: 'help'}, h('code', {}, e.name)))); } };
PAGES.settings = () => {
  const head = header(t('settings'), segment(S.target, [['current', t('this_game')], ['next', t('next_game')]], (v) => { S.target = v; drawView(); }));
  if (!S.game.connected) return [head, offlineNote()];
  if (!S.settings || !S.meta) return [head, h('div', {class: 'empty'}, t('working'))];
  const vals = S.target === 'next' ? S.settings.next : S.settings.current;
  const all = S.meta.settings.filter((e) => settingVisible(e) && e.name in vals);
  const plain = plainText, q = plain(S.find.trim());
  const level = (e) => S.expert || e.level < 2;
  const groups = [...new Set(all.filter(level).map((e) => e.group))].sort((a, b) => (a === 'NETWORK' ? -1 : b === 'NETWORK' ? 1 : a === 'OTHER' ? 1 : b === 'OTHER' ? -1 : 0));
  if (!groups.includes(S.cat)) S.cat = groups[0];
  const gname = (g) => (S.meta.groups[g] || [g, g])[LANG === 'cs' ? 1 : 0];
  const list = q ? all.filter((e) => plain([e.name, e.en, e.cs, e.helpEn, e.helpCs].join(' ')).includes(q)) : all.filter((e) => e.group === S.cat && level(e));
  const subs = [...new Set(list.map((e) => (q ? '' : e.sub || '')))];
  const search = h('input', {type: 'search', id: 'find', placeholder: t('search'), 'aria-label': t('search'), value: S.find, oninput: (e) => { S.find = e.target.value; const p = e.target.selectionStart; drawView(); $('find').focus(); $('find').setSelectionRange(p, p); }});
  return [head, S.target === 'next' ? h('div', {class: 'note', style: {marginBottom: '18px'}}, t('next_help')) : null, h('div', {class: 'set'},
    h('div', {class: 'stack side', style: {gap: '12px'}}, search, h('div', {class: 'cats'}, groups.map((g) => h('button', {type: 'button', 'aria-pressed': String(!q && g === S.cat), onclick: () => { S.cat = g; S.find = ''; drawView(); $('main').scrollTop = 0; }}, gname(g)))), h('label', {class: 'row', style: {flexWrap: 'nowrap'}}, h('input', {type: 'checkbox', checked: S.expert, onchange: (e) => { S.expert = e.target.checked; drawView(); }}), t('expert'))),
    h('div', {class: 'stack'}, list.length ? subs.map((s) => h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, q ? t('all_found') : s ? gname(s) : gname(S.cat))), list.filter((e) => q || (e.sub || '') === s).slice(0, 80).map((e) => safeOption(e)))) : h('div', {class: 'empty'}, t('none_found'))))];
};

/* ---- saves ---- */
PAGES.saves = () => {
  const reload = () => loadView();
  const file = h('input', {type: 'file', accept: '.sav', class: 'sr', tabindex: '-1', onchange: async () => {
    const f = file.files[0]; if (!f) return;
    try { toast(t('working')); await api('saves/file?name=' + encodeURIComponent(f.name), undefined, {method: 'PUT', body: f}); toast(t('uploaded')); await reload(); } catch (e) { report(e); }
    file.value = '';
  }});
  const name = draft('save', {placeholder: t('save_as'), 'aria-label': t('save_as'), maxlength: '90', required: true});
  const load = async (s) => { if (await ask({title: t('load_ask', s.name), help: t('load_help'), ok: t('load')})) { toast(t('working')); await api('saves', {action: 'load', name: s.name, auto: s.auto}); toast(t('loading_game')); await reload(); } };
  const drop = async (s) => { if (await ask({title: t('delete_ask', s.name), help: t('delete_help'), ok: t('delete'), bad: true})) { await api('saves', {action: 'delete', name: s.name, auto: s.auto}); toast(t('deleted')); await reload(); } };
  const url = (s) => `api/saves/file?name=${encodeURIComponent(s.name)}&auto=${s.auto ? 1 : 0}`;
  const items = (s) => [s.name, S.game.connected ? [t('load'), () => load(s)] : false, [t('download'), () => { h('a', {href: url(s), download: s.name}).click(); }], null, [t('delete'), () => drop(s), 'bad']];
  const row = (s) => h('tr', {oncontextmenu: contextMenu(() => items(s))}, h('td', {}, s.name.replace(/\.sav$/i, ''), ' ', s.auto ? h('span', {class: 'tag'}, t('autosave')) : null), h('td', {class: 'nowrap'}, when(s.time)), h('td', {class: 'num'}, bytes(s.size)), h('td', {}, h('div', {class: 'row', style: {justifyContent: 'flex-end'}},
    S.game.connected ? button(t('load'), act(() => load(s)), 'small') : null, h('a', {class: 'btn small', style: {textDecoration: 'none', color: 'inherit'}, href: url(s), download: s.name}, t('download')), button(t('delete'), act(() => drop(s)), 'small bad'))));
  return [header(t('saves'), button(t('upload'), () => file.click()), file, S.game.connected ? button(t('new_map'), act(async () => {
    const r = await ask({title: t('new_map_ask'), help: t('new_map_help'), ok: t('create'), bad: true, fields: h('label', {class: 'field'}, t('seed'), h('input', {name: 'value', inputmode: 'numeric', pattern: '[0-9]*', maxlength: '10'}))});
    if (r) { await api('action', {action: 'newgame', value: r.value}); toast(t('map_created')); }
  }), 'bad') : null), offlineNote(), h('div', {class: 'stack'},
    S.game.connected ? h('form', {class: 'row', onsubmit: async (e) => { e.preventDefault(); try { await api('saves', {action: 'save', name: name.value.trim()}); toast(t('game_saved')); S.drafts.save = ''; await new Promise((r) => setTimeout(r, 1500)); await reload(); } catch (x) { report(x); } }}, name, h('button', {class: 'btn go'}, t('save_game'))) : null,
    h('section', {class: 'sheet'}, !S.saves ? h('div', {class: 'empty'}, t('working')) : S.saves.length ? h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, t('file')), h('th', {}, t('time')), h('th', {class: 'num'}, t('size')), h('th', {}, h('span', {class: 'sr'}, t('action'))))), h('tbody', {}, S.saves.map(row)))) : h('div', {class: 'empty'}, t('no_saves'))))];
};

/* ---- console ---- */
PAGES.console = () => {
  let pos = S.consoleHistory.length;
  const input = draft('console', {placeholder: t('command'), 'aria-label': t('command'), autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', maxlength: '450', onkeydown: (e) => {
    if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
    e.preventDefault(); pos = Math.max(0, Math.min(S.consoleHistory.length, pos + (e.key === 'ArrowUp' ? -1 : 1))); input.value = S.drafts.console = S.consoleHistory[pos] || '';
  }});
  const box = h('div', {class: 'lines log', id: 'console-lines', tabindex: '0'}, S.console.length ? null : h('div', {class: 'soft'}, t('console_help')), S.console.map(([x, c]) => h('div', {class: c}, x)));
  setTimeout(() => { box.scrollTop = box.scrollHeight; });
  return [header(t('console')), offlineNote(), h('section', {class: 'sheet chat'}, box, h('form', {class: 'send', onsubmit: async (e) => {
    e.preventDefault(); const c = input.value.trim(); if (!c) return;
    S.consoleHistory.push(c); pos = S.consoleHistory.length; input.value = S.drafts.console = ''; pushConsole('> ' + c, 'in');
    try { const r = await api('console', {command: c}); if (!r.lines || !r.lines.length) pushConsole(t('no_output'), 'soft'); else r.lines.forEach((l) => pushConsole(l)); } catch (x) { report(x); }
  }}, input, h('button', {class: 'btn go'}, t('run'))))];
};

/* ---- records ---- */
async function loadRecords() { if (S.recordTab === 'actions') S.audit = await api('audit'); else S.log = (await api('log')).text; }
PAGES.records = () => {
  const tab = (v) => { S.recordTab = v; drawView(); loadView().catch(report); };
  let body;
  if (S.recordTab === 'actions') body = S.audit && S.audit.length ? h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, ['time', 'who', 'action', 'detail'].map((k) => h('th', {}, t(k))))), h('tbody', {}, S.audit.map((a) => h('tr', {}, h('td', {class: 'nowrap'}, when(a.time)), h('td', {}, a.admin), h('td', {class: 'nowrap'}, TEXT['a_' + a.action] ? t('a_' + a.action) : a.action), h('td', {style: {overflowWrap: 'anywhere'}}, a.detail)))))) : h('div', {class: 'empty'}, t(S.audit ? 'nothing_yet' : 'working'));
  else { body = h('div', {class: 'lines log', style: {height: 'calc(100dvh - 170px)'}, tabindex: '0'}, S.log === null ? t('working') : S.log || t('nothing_yet')); setTimeout(() => { body.scrollTop = body.scrollHeight; }); }
  return [header(t('records'), segment(S.recordTab, [['actions', t('actions')], ['log', t('server_log')]], tab), button(t('refresh'), act(loadView))), h('section', {class: 'sheet'}, body)];
};

/* ---- administrators ---- */
PAGES.admins = () => {
  const pw = (name, label, ac) => passwordField(name, label, {autocomplete: ac, required: true, minlength: ac === 'new-password' ? '10' : null, placeholder: ac === 'new-password' ? t('password_rule') : null});
  const mine = h('form', {class: 'pad stack', style: {gap: '14px', padding: '14px 16px'}, onsubmit: async (e) => { e.preventDefault(); try { const d = Object.fromEntries(new FormData(mine)), wrong = samePasswords(d); if (wrong) throw new ApiError(wrong); await api('profile', d); mine.reset(); toast(t('password_changed')); } catch (x) { report(x); } }}, h('input', {type: 'text', class: 'sr', autocomplete: 'username', value: S.me.name, tabindex: '-1', 'aria-hidden': 'true', readOnly: true}), pw('old', 'old_password', 'current-password'), pw('new', 'new_password', 'new-password'), pw('repeat', 'repeat_password', 'new-password'), h('div', {}, h('button', {class: 'btn go'}, t('change_password'))));
  return [header(t('admins'), button(t('add_admin'), act(async () => {
    const r = await ask({title: t('add_admin'), ok: t('add_admin'), check: samePasswords, fields: [h('label', {class: 'field'}, t('user_name'), h('input', {name: 'name', required: true, pattern: '[A-Za-z0-9._\\-]{2,32}', autocomplete: 'off', autocapitalize: 'none'})), pw('password', 'password', 'new-password'), pw('repeat', 'repeat_password', 'new-password')]});
    if (r) { await api('admins', {action: 'create', ...r}); toast(t('admin_created')); await loadView(); }
  }), 'go')), h('div', {class: 'split'}, h('section', {class: 'sheet'}, h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, t('name')), h('th', {}, t('added')), h('th', {}, t('last_login')), h('th', {}, h('span', {class: 'sr'}, t('action'))))), h('tbody', {}, (S.admins || []).map((a) => h('tr', {}, h('td', {}, h('b', {}, a.name)), h('td', {class: 'nowrap'}, when(a.created)), h('td', {class: 'nowrap'}, a.lastLogin ? when(a.lastLogin) : t('never')), h('td', {class: 'num'}, a.name === S.me.name ? null : button(t('remove'), act(async () => { if (await ask({title: t('admin_delete_ask', a.name), help: t('admin_delete_help'), ok: t('remove'), bad: true})) { await api('admins', {action: 'delete', id: a.id}); toast(t('admin_deleted')); await loadView(); } }), 'small bad')))))))),
    h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('my_password'))), mine))];
};
