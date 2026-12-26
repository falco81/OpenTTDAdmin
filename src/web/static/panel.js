'use strict';
/* ---- administration over the live game ----
 * A panel beside the running game. It shows the same pages as the rest of the interface, so
 * everything works here too, and starts with a page of what is needed most often. While it is
 * open, S.over is true and S.view is the page inside. */
const PANEL_GROUPS = [['quick', 'overview', 'status'], ['players', 'companies', 'world', 'map', 'chat'], ['messages', 'rules', 'settings', 'mods', 'saves'], ['backups', 'console', 'records', 'admins', 'updates']];
const PANEL_MIN = 400;
const panelWish = (() => { try { return {width: 640, left: false, wide: false, ...JSON.parse(localStorage.getItem('panel') || '{}')}; } catch (e) { return {width: 640, left: false, wide: false}; } })();
const keepWish = () => { try { localStorage.setItem('panel', JSON.stringify(panelWish)); } catch (e) { /* optional */ } };
/** The element that scrolls the page. */
const scroller = () => $(S.over ? 'panel-body' : 'main');
const isFull = () => document.fullscreenElement === document.documentElement;
/** The whole interface goes full screen, so the panel, questions and notices stay reachable. */
async function toggleFull() {
  try {
    if (isFull()) { await document.exitFullscreen(); return; }
    await document.documentElement.requestFullscreen();
    // Esc closes windows of the game and questions. Holding it still leaves full screen.
    if (navigator.keyboard && navigator.keyboard.lock) await navigator.keyboard.lock(['Escape']);
  } catch (e) { /* the browser does not allow it */ }
  if (!S.over) focusGame();
}
const focusGame = () => { const f = document.querySelector('#stage iframe'); if (f) f.contentWindow.focus(); };

function openPanel(view) {
  if (S.over) { if (view) go(view); return; }
  if (S.view !== 'live') go('live');
  S.over = true;
  go(view || S.panelView || 'quick');
  const on = document.querySelector('#panel-rail [aria-current]'); if (on) on.focus({preventScroll: true});
}
function closePanel() {
  if (!S.over) return;
  S.over = false; S.view = 'live';
  refreshTop(); drawView();
  focusGame();
}
const togglePanel = () => (S.over ? closePanel() : openPanel());
/** Alt+Q works in the game as well. The game must not see the key. */
function panelKey(e) {
  if (e.code !== 'KeyQ' || !e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
  if (!S.me || !(S.over || S.view === 'live') || e.type === 'keydown' && document.querySelector('dialog[open]')) return;
  e.preventDefault(); e.stopImmediatePropagation();
  if (e.type === 'keydown' && !e.repeat) togglePanel();
}
function watchKeys(w) { for (const k of ['keydown', 'keyup']) w.addEventListener(k, panelKey, true); }
watchKeys(window);
document.addEventListener('fullscreenchange', () => {
  document.documentElement.classList.toggle('game-full', isFull());
  if (S.me) { drawPanel(); if (S.over || S.view === 'live') drawLiveBar(); }
});

function sizePanel() {
  const p = $('panel'), room = $('main').clientWidth;
  p.style.setProperty('--panel', (panelWish.wide || room < 760 ? room : Math.max(PANEL_MIN, Math.min(panelWish.width, room))) + 'px');
  const bar = $('live-bar'); // its buttons stay in reach
  p.style.top = (bar ? bar.offsetHeight : 0) + 'px';
  p.classList.toggle('left', panelWish.left);
}
window.addEventListener('resize', () => { if (S.over) sizePanel(); });
function grip() {
  const move = (x) => { const r = $('main').getBoundingClientRect(); panelWish.wide = false; panelWish.width = Math.round(Math.max(PANEL_MIN, Math.min(r.width, panelWish.left ? x - r.left : r.right - x))); sizePanel(); };
  const g = h('div', {id: 'panel-grip', role: 'separator', tabindex: '0', 'aria-orientation': 'vertical', 'aria-label': t('pn_width'), title: t('pn_width')});
  g.onpointerdown = (e) => { e.preventDefault(); g.setPointerCapture(e.pointerId); g.onpointermove = (m) => move(m.clientX); };
  g.onpointerup = g.onpointercancel = () => { g.onpointermove = null; keepWish(); drawPanel(); };
  g.onkeydown = (e) => { const d = {ArrowLeft: -40, ArrowRight: 40}[e.key]; if (!d) return; e.preventDefault(); const r = g.getBoundingClientRect(); move(r.left + r.width / 2 + d); keepWish(); };
  return g;
}
/** The frame of the panel and the tab that opens it in full screen. */
function drawPanel() {
  const p = $('panel'); if (!p) return;
  p.classList.toggle('open', !!S.over);
  $('panel-tab').hidden = !!S.over || !isFull() || S.view !== 'live';
  $('panel-tab').replaceChildren(icon('admins'), h('span', {}, t('pn_tab')), S.unread ? h('b', {}, S.unread) : '');
  if (!S.over) return;
  sizePanel();
  const badge = navBadges(), focus = document.activeElement && document.activeElement.dataset.focus;
  const tool = (name, label, fn, more) => h('button', {class: 'icon', type: 'button', title: label, 'aria-label': label, 'data-focus': 'pn-' + name, onclick: fn, ...more}, icon(name));
  $('panel-head').replaceChildren(h('img', {src: 'favicon.svg', alt: ''}), h('b', {class: 'grow'}, t('pn_title')),
    h('span', {class: 'clock', id: 'panel-clock'}, gameDate(S.game.date)),
    S.game.connected ? tool(S.game.paused ? 'play' : 'pause', t(S.game.paused ? 'unpause' : 'pause'), togglePause, {class: 'icon' + (S.game.paused ? ' lit' : '')}) : '',
    tool('swap', t('pn_side'), () => { panelWish.left = !panelWish.left; keepWish(); drawPanel(); }),
    tool(panelWish.wide ? 'narrow' : 'widen', t(panelWish.wide ? 'pn_narrow' : 'pn_wide'), () => { panelWish.wide = !panelWish.wide; keepWish(); drawPanel(); refreshView(); }),
    tool(isFull() ? 'unfull' : 'full', t(isFull() ? 'pn_unfull' : 'fullscreen'), toggleFull),
    tool('close', t('pn_close'), closePanel));
  $('panel-rail').replaceChildren(...PANEL_GROUPS.map((g) => h('div', {}, g.map((v) => h('button', {type: 'button', title: t(v), 'aria-label': t(v), 'aria-current': S.view === v ? 'page' : null, 'data-focus': 'pr-' + v, onclick: () => go(v)}, icon(v), h('span', {}, t(v)), badge[v] ? h('i', {class: 'badge'}, badge[v]) : null)))));
  if (focus && /^p[nr]-/.test(focus)) { const n = p.querySelector(`[data-focus="${focus}"]`); if (n) n.focus({preventScroll: true}); }
}
const panelParts = () => [
  h('button', {id: 'panel-tab', type: 'button', hidden: true, onclick: () => openPanel()}),
  h('div', {id: 'panel'}, grip(), h('header', {id: 'panel-head'}), h('div', {id: 'panel-rail', role: 'navigation', 'aria-label': t('pn_title')}), h('div', {id: 'panel-body'}, h('div', {id: 'view', style: {display: 'contents'}})))];

/* ---- the first page ---- */
async function saveNow() { await api('saves', {action: 'save', name: 'web-' + new Date().toISOString().slice(0, 16).replace(/[-:T]/g, '')}); toast(t('game_saved')); }
PAGES.quick = () => {
  const g = S.game, me = myClient(), up = g.connected, inside = (id) => S.clients.filter((c) => c.company === id).length;
  const tile = (name, label, fn, cls, off) => h('button', {type: 'button', class: 'do ' + (cls || ''), 'data-focus': 'do-' + name, disabled: !!off, onclick: act(fn)}, icon(name), h('span', {}, label));
  const tool = (name, label, fn, id, cls, on) => h('button', {type: 'button', class: 'icon ' + (cls || ''), title: label, 'aria-label': label, 'aria-pressed': on === undefined ? null : String(on), 'data-focus': 'q' + name + id, onclick: act(fn)}, icon(name));
  const player = (c) => {
    const mine = me && me.id === c.id, firm = companyById(c.company);
    return h('li', {oncontextmenu: contextMenu(() => playerItems(c))}, firm ? livery(firm) : h('i', {class: 'livery none'}), h('div', {class: 'who'}, h('b', {}, c.name), h('span', {class: 'soft'}, companyName(c.company))), mine ? h('span', {class: 'tag'}, t('pn_you')) : null,
      h('div', {class: 'acts'}, mine ? null : tool('chat', t('write'), () => players.write(c), c.id), c.company === 255 ? null : tool('eye', t('pn_watch'), async () => { await api('action', {action: 'move', client: c.id, company: 255}); toast(t('moved')); }, c.id), mine ? null : tool('out', t('kick'), () => players.kick(c), c.id, 'bad'), more(() => playerItems(c), 'qp' + c.id)));
  };
  const firm = (c) => h('li', {oncontextmenu: contextMenu(() => companyItems(c))}, livery(c), h('div', {class: 'who'}, h('button', {type: 'button', class: 'plain', 'data-focus': 'qc' + c.id, onclick: () => pickCompany(c.id)}, h('b', {}, c.name)), h('span', {class: 'soft'}, `${money(c.value)} · ${t('pn_vehicles', num(total(c.vehicles)))}`)), companyTags(c),
    h('div', {class: 'acts'}, me && me.company === c.id ? null : tool('play', t('play_as'), () => playAs(c.id), c.id), tool(c.open ? 'unlock' : 'lock', t(c.open ? 'pn_lock' : 'pn_open'), () => openCompany(c, !c.open), c.id, '', !!c.open), more(() => companyItems(c), 'qm' + c.id)));
  return [offlineNote(), h('div', {class: 'quick'},
    h('div', {class: 'dos'}, tile(g.paused ? 'play' : 'pause', t(g.paused ? 'unpause' : 'pause'), togglePause, g.paused ? 'lit' : '', !up), tile('messages', t('live_message'), liveMessage, '', !up), tile('saves', t('save_now'), saveNow, '', !up), tile('backups', t('pn_backup'), () => go('backups')), tile('map', t('pn_newmap'), () => go('saves'), '', !up), tile('restart', t('restart'), () => service('restart'), 'bad', S.busy || g.missing)),
    me ? h('section', {class: 'sheet'}, h('div', {class: 'pad row me'}, h('b', {class: 'grow'}, t('play_for')), playBox('panel-as'))) : null,
    h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('players')), h('span', {class: 'soft'}, num(S.clients.length))), S.clients.length ? h('ul', {class: 'rows'}, S.clients.map(player)) : h('div', {class: 'empty'}, t('no_players'))),
    h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('companies')), h('span', {class: 'soft'}, `${S.companies.length} / 15`)), S.companies.length ? h('ul', {class: 'rows'}, [...S.companies].sort((a, b) => inside(b.id) - inside(a.id) || b.value - a.value).map(firm)) : h('div', {class: 'empty'}, t('no_companies'))),
    chatBox())];
};
