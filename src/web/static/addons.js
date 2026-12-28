'use strict';
/* ---- computer players, game scripts, scenarios and height maps ----
 * They share the page, the catalogue and the pictures with mods, see mods.js. */
const ADD_KINDS = ['newgrf', 'ai', 'gs', 'scenario', 'heightmap'];
const ADD_ICONS = {newgrf: 'mixed', ai: 'ai', gs: 'goals', scenario: 'scenario', heightmap: 'landscape'};
Object.assign(KIND_ICONS, {
  ai: 'M6 8h12v10H6zM12 8V4.500M12 4.500h.01M9.500 12v1.500M14.500 12v1.500M9.500 15.800h5M3.500 11v4M20.500 11v4', goals: 'M7 4h10v5a5 5 0 0 1-10 0zM7 5.500H4c0 3 1 4.500 3.300 4.500M17 5.500h3c0 3-1 4.500-3.300 4.500M12 14v3.500M8.500 20h7M10 17.500h4',
  growth: 'M4 20V13h4v7M10 20V9h4v11M16 20V4h4v16M3 20h18', economy: 'M12 3.500a8.500 8.500 0 1 0 0 17 8.500 8.500 0 0 0 0-17zM14.800 9c-.6-1-1.600-1.400-2.800-1.400-1.600 0-2.700.8-2.700 2.100 0 3 5.600 1.500 5.600 4.500 0 1.400-1.200 2.200-2.900 2.200-1.300 0-2.400-.5-3-1.500M12 6v12',
  scenario: 'M3 6l6-2.500 6 2.500 6-2.500V18l-6 2.500L9 18l-6 2.500zM9 3.500V18M15 6v14.500', temperate: 'M12 3l5 7h-3l4 6H6l4-6H7zM12 16v5', arctic: 'M12 3v18M4.200 7.500l15.600 9M19.800 7.500l-15.600 9M9.500 4.500 12 7l2.500-2.500M9.500 19.500 12 17l2.500 2.500',
  tropic: 'M12 21c-.5-5 0-8 1.500-11M13.500 10C11 7 7 7 4.500 9.500M13.500 10c-1-3-4-5-7-5M13.500 10c1.500-3 5-4 7-2.500M13.500 10c2.500-.5 5 1.500 5.500 4M7 21h11', toyland: 'M12 4a5 5 0 1 0 0 10 5 5 0 0 0 0-10zM12 14v7M9 9.500c1-2 4-2 5 0',
  flat: 'M3 16h18M5 12h5M14 12h5M3 20h18', hilly: 'M3 18c3-7 6-7 9-1 2-5 6-6 9 1zM3 21h18', mountainous: 'M2.500 19 9 6l4.500 8 2.500-4 5.500 9zM7 10l2 1.500 2-1.500'
});
const isMapKind = (k) => k === 'scenario' || k === 'heightmap';
const isAddon = (k = S.addKind) => !!k && k !== 'newgrf';
const KINDS_OF = {ai: ['mixed', 'trains', 'road', 'aircraft', 'ships', 'other'], gs: ['goals', 'growth', 'economy', 'other'], scenario: ['temperate', 'arctic', 'tropic', 'toyland', 'other'], heightmap: ['flat', 'hilly', 'mountainous', 'other']};
const kindsOf = (k) => KINDS_OF[k] || MOD_KINDS;
const kindLabel = (x) => { const own = `ak_${x.type}_${x.kind}`; return t(TEXT[own] ? own : 'mk_' + (x.kind || 'other')); };
const addonsOf = (kind) => (S.addons ? S.addons.files.filter((f) => f.type === kind) : []);
const scriptsOf = (kind) => addonsOf(kind).filter((f) => f.script);
const scriptNamed = (kind, name) => scriptsOf(kind).find((f) => f.script.name === name);
const isMapFrom = (from) => /^(scenario|heightmap):/.test(from);
/** Name of what a map starts from: a saved game, a scenario or a height map. */
const fromName = (from) => { const [k, id] = from.split(':'); if (!isMapFrom(from)) return from.replace(/\.sav$/i, ''); const f = addonsOf(k).find((x) => x.id === id); return `${t('add_one_' + k)}: ${f ? f.name : id}`; };

async function loadAddons() {
  S.addons = await api('addons');
  if (S.update) { const f = S.update.mods.found; if (f) { f.addons = S.addons.found; refreshTop(); } }
  if (S.view === 'mods' && S.modTab === 'run' && (S.addKind === 'ai' || S.addKind === 'gs')) await loadRunningAddons();
}
/** Which scripts run is only in a saved game, so it is read when somebody looks. */
async function loadRunningAddons() {
  if (!S.game.connected || S.mods.busy) return;
  try { S.addRun = await api('addons/running'); S.addRunError = null; } catch (e) { S.addRun = null; S.addRunError = e.message; }
}
const openKind = (kind) => act(async () => {
  if (kind === S.addKind) return;
  const keep = S.addKept = S.addKept || {};
  keep[S.addKind] = {cat: S.modCat, filter: S.modFilter, search: S.drafts.modSearch, tab: S.modTab};
  const was = keep[kind] || {};
  S.addKind = kind; S.modCat = was.cat || null; S.drafts.modSearch = was.search || '';
  S.modFilter = was.filter || {kind: isMapKind(kind) ? '' : 'known', region: '', by: '', old: false};
  await openModTab(was.tab || (S.modTab === 'catalogue' ? 'catalogue' : 'files'));
})();
function kindSwitch() {
  const found = S.mods.found || {}, count = (k) => (k === 'newgrf' ? (found.mods || []) : (S.addons ? S.addons.found : found.addons || []).filter((u) => u.type === k)).length;
  return h('div', {class: 'add-kinds', role: 'group', 'aria-label': t('add_kinds')}, ADD_KINDS.map((k) => h('button', {type: 'button', 'aria-pressed': String(k === S.addKind), 'data-focus': 'add-' + k, onclick: () => openKind(k)},
    modKindIcon(ADD_ICONS[k]), h('span', {}, h('b', {}, t('add_' + k)), h('span', {class: 'soft hint block'}, t('add_brief_' + k))), count(k) ? h('span', {class: 'tag warn', title: t('mod_updates_n', count(k))}, count(k)) : null)));
}
/** The first sentence of the author. */
const briefText = (x) => (x.text || '').split('\n').find((l) => /\p{L}{2}/u.test(l)) || '';
/** Makes links in a text clickable. */
const linked = (text) => text.split(/(https?:\/\/[^\s<>"')\]]+[^\s<>"')\].,;:!?])/).map((p, i) => (i % 2 ? h('a', {href: p, target: '_blank', rel: 'noopener noreferrer'}, p) : p));
/** Shows a plain readme with headings, lists and paragraphs. Tables and drawings of letters keep their places. */
function readable(text) {
  const out = [], lines = text.replace(/\t/g, '    ').split('\n').map((l) => l.trimEnd()), rule = (l) => /^\s*([=\-~*_#+])\1{2,}\s*$/.test(l || ''), item = /^(\s*)(?:[-*•+]|\d{1,2}[.)])\s+(\S.*)$/;
  let para = [], list = null, table = [];
  const flush = () => {
    if (para.length) out.push(h('p', {}, para.flatMap((l, i) => { const joined = i && para[i - 1].length > 55; return [i ? (joined ? ' ' : h('br')) : null, ...linked(l.trim())]; })));
    if (list) out.push(h('ul', {class: 'plain-list'}, list.map((l) => h('li', {class: l.deep ? 'deep' : null}, linked(l.text)))));
    if (table.length) out.push(h('pre', {tabindex: '0'}, table.join('\n')));
    para = []; list = null; table = [];
  };
  const heading = (l, small) => { flush(); out.push(h(small ? 'h4' : 'h3', {}, l.replace(/^#+\s*|\s*[#=]+$/g, '').trim())); };
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i], m = item.exec(l);
    if (!l.trim()) { flush(); continue; }
    if (rule(l)) { flush(); continue; }
    if (/^#{1,6}\s+\S/.test(l)) { heading(l, !/^##?\s/.test(l)); continue; }
    if (rule(lines[i + 1]) && !/^\s*[|+]/.test(l) && l.length < 90 && !para.length) { heading(l, !/^\s*=/.test(lines[i + 1])); i++; continue; }
    if (m) { if (para.length || table.length) flush(); (list = list || []).push({text: m[2], deep: m[1].length > 3}); continue; }
    if (list && /^\s{2,}\S/.test(l)) { list[list.length - 1].text += ' ' + l.trim(); continue; }
    if (/\S {3,}\S|^\s*[|+].*[|+]\s*$/.test(l)) { if (para.length || list) flush(); table.push(l); continue; }
    if (list || table.length) flush();
    para.push(l);
  }
  flush();
  return h('div', {class: 'readme'}, out);
}
const README_SMALL = 3 << 20;
/** What the author has written: the description from the catalogue, the readme inside the package and names of settings. */
function authorText(x) {
  const own = x.fixed ? t('gs_own_text') : x.text, set = x.script ? x.script.settings.filter((s) => !s.dev) : (x.settings || []).filter((s) => s.name), body = h('div', {class: 'detail-body', role: 'tabpanel', tabindex: '0'}), tabs = h('div', {class: 'seg plain', role: 'tablist'});
  const about = () => [own ? readable(own) : h('div', {class: 'soft'}, t('about_none')), x.url && /^https?:/.test(x.url) ? h('div', {class: 'detail-web'}, h('span', {class: 'soft'}, t('about_web')), modLink(x.url)) : null];
  const load = async (fetch) => {
    body.replaceChildren(h('div', {class: 'detail-wait soft', role: 'status'}, h('span', {class: 'spin'}), t('readme_loading')));
    let show;
    try {
      const r = await api(`mods/readme?key=${encodeURIComponent(modKey(x))}${fetch ? '&fetch=1' : ''}`);
      show = r.text ? readable(r.text) : r.known ? h('div', {class: 'soft'}, t('readme_none')) : h('div', {class: 'detail-ask'}, h('div', {class: 'soft'}, t('readme_big', size(x.size))), button(t('readme_get'), () => load(true)));
    } catch (e) { show = h('div', {class: 'detail-ask'}, h('div', {class: 'soft'}, t('readme_failed')), button(t('readme_again'), () => load(true))); }
    if (now === 'readme') body.replaceChildren(show);
  };
  let now = '';
  const open = (tab) => {
    now = tab;
    tabs.querySelectorAll('button').forEach((b) => { b.setAttribute('aria-selected', String(b.dataset.tab === tab)); b.classList.toggle('on', b.dataset.tab === tab); });
    body.scrollTop = 0;
    if (tab === 'readme') load(!!x.content && x.size <= README_SMALL);
    else body.replaceChildren(...(tab === 'about' ? about().filter(Boolean) : [h('dl', {class: 'detail-set'}, set.flatMap((s) => { const title = s.text && x.script ? s.text : s.name || s.text, more = x.script ? (s.bool ? t(s.def ? 'yes' : 'no') : (new Map(s.values).get(s.def) || num(s.def))) : s.text || ''; return [h('dt', {}, title), h('dd', {class: 'soft'}, x.script ? t('add_default', more) : more)]; }))]));
  };
  tabs.append(...[['about', t('about_tab')], x.fixed ? null : ['readme', 'Readme'], set.length ? ['set', t('mod_settings')] : null].filter(Boolean).map(([k, l]) => h('button', {type: 'button', role: 'tab', 'data-tab': k, onclick: () => open(k)}, l)));
  open('about');
  return h('div', {class: 'detail-text'}, tabs, body);
}

/* ---- pictures ---- */
const coverHue = (x) => [...(x.name || '')].reduce((n, c) => (n * 31 + c.codePointAt(0)) % 360, 7);
/** Scripts have no graphics, so their cover shows what they do. */
function scriptCover(x, large) {
  const icons = x.type === 'ai' ? (x.does && x.does.length ? x.does : ['ai']) : [x.kind === 'other' || !x.kind ? 'goals' : x.kind];
  return h('div', {class: 'mod-pic add-cover' + (large ? ' large' : ''), style: {background: `linear-gradient(155deg, hsl(${coverHue(x)} 38% 40%), hsl(${(coverHue(x) + 35) % 360} 42% 24%))`}}, h('div', {class: 'cover-icons'}, icons.map((k) => modKindIcon(k))), h('span', {class: 'cover-name', 'aria-hidden': 'true'}, x.name));
}
/** What the picture was made from, and what a script can be asked for. */
function addonFacts(x) {
  const rows = [], m = x.map, s = x.script;
  if (x.type === 'ai' && x.does && x.does.length) rows.push([t('add_uses'), x.does.map((k) => t('mk_' + k)).join(', ')]);
  if (m) rows.push([t(x.type === 'heightmap' ? 'add_image' : 'add_size'), `${num(m.x)} × ${num(m.y)}`]);
  if (m && x.type === 'scenario') rows.push([t('add_year'), String(m.year)], [t('add_climate'), kindLabel({type: 'scenario', kind: ['temperate', 'arctic', 'tropic', 'toyland'][m.climate]})], [t('add_towns'), num(m.towns || 0)], [t('add_industries'), num(m.industries || 0)]);
  if (m && m.mods && m.mods.length) rows.push([t('mods'), m.mods.join(', ')]);
  if (s) rows.push([t('add_author'), s.author], [t('mod_settings'), s.settings.length ? num(s.settings.length) : t('add_no_settings')]);
  return rows.length ? h('dl', {class: 'add-facts'}, rows.flatMap(([a, b]) => [h('dt', {}, a), h('dd', {}, b)])) : null;
}

/* ---- settings of scripts ---- */
const readSettings = (text) => Object.fromEntries((text || '').split(',').filter(Boolean).map((p) => { const i = p.lastIndexOf('='); return [p.slice(0, i), +p.slice(i + 1)]; }));
const changedSettings = (s, text) => { const v = readSettings(text); return s.settings.filter((x) => x.name in v && v[x.name] !== x.def).length; };
function scriptFields(s, text) {
  const v = readSettings(text), box = h('div', {class: 'stack', style: {gap: '16px'}});
  const field = (x, i) => {
    const now = x.name in v ? v[x.name] : x.def, title = x.text || x.name, name = 's' + i, plain = x.values.length ? new Map(x.values) : null;
    if (x.bool) return h('label', {class: 'pic-kind'}, h('span', {class: 'switch'}, h('input', {type: 'checkbox', name, checked: !!now}), h('span')), h('span', {}, title));
    if (plain && x.max - x.min < 200 && plain.size >= x.max - x.min + 1) return h('label', {class: 'field'}, title, h('select', {name}, x.values.map(([n, l]) => h('option', {value: String(n), selected: n === now}, l))));
    return h('label', {class: 'field'}, title, h('input', {type: 'number', name, required: true, min: String(x.min), max: String(x.max), step: String(x.step), value: String(now)}), h('span', {class: 'soft hint'}, t('mod_range', num(x.min), num(x.max)) + ' · ' + t('add_default', num(x.def)) + x.values.map(([n, l]) => ` · ${n} = ${l}`).join('')));
  };
  const all = s.settings.map((x, i) => [x, field(x, i)]), dev = all.filter(([x]) => x.dev);
  const reset = () => s.settings.forEach((x, i) => { const e = box.querySelector(`[name=s${i}]`); if (x.bool) e.checked = !!x.def; else e.value = x.def; });
  box.append(...(all.length ? [h('div', {}, button(t('mod_defaults'), reset, 'small'))] : [h('div', {class: 'soft'}, t('add_no_settings_help'))]), ...all.filter(([x]) => !x.dev).map(([, e]) => e), ...(dev.length ? [h('details', {}, h('summary', {class: 'soft'}, t('add_dev')), h('div', {class: 'stack', style: {gap: '16px', paddingTop: '12px'}}, dev.map(([, e]) => e)))] : []));
  return box;
}
const settingsFrom = (s, r) => s.settings.map((x, i) => [x, x.bool ? (r['s' + i] ? 1 : 0) : +r['s' + i]]).filter(([x, v]) => v !== x.def).map(([x, v]) => `${x.name}=${v}`).join(',');
/** Asks for settings of a script and returns them the way the game writes them, null when cancelled. */
async function askScript(f, text, {title, ok, help, bad} = {}) {
  const r = await ask({title: title || f.name, ok: ok || t('mod_use'), help, bad, wide: f.script.settings.length > 4, fields: scriptFields(f.script, text)});
  return r && settingsFrom(f.script, r);
}

/* ---- the catalogue ---- */
const reloadAddons = async () => { await loadMods(); if (S.modCat && !S.modCat.error) await findMods(0).catch(() => {}); drawView(); };
/** Installs one item with everything it needs. */
const installAddon = (x) => act(async () => {
  const kind = x.type, update = x.state === 'update', on = S.game.connected, check = (name, title, text, checked, off) => h('label', {class: 'mod-pick'}, h('input', {type: 'checkbox', name, checked, disabled: off}), h('span', {}, h('b', {}, title), h('span', {class: 'soft hint block'}, text)));
  const fields = update || isMapKind(kind) ? null : h('div', {class: 'stack', style: {gap: '12px'}},
    check('new', t('add_use_new_' + kind), t('add_use_new_help_' + kind), kind === 'ai'),
    check('run', t('add_use_run_' + kind), on ? t('add_use_run_help_' + kind) : t('gup_offline_short'), false, !on),
    kind === 'gs' ? h('div', {class: 'note'}, t('add_gs_one')) : null);
  const r = await ask({title: t(update ? 'mod_update_ask' : 'mod_install_ask', x.name), ok: t(update ? 'mod_update' : 'mod_install'), help: h('span', {}, t(update ? 'add_update_help' : isMapKind(kind) ? 'add_install_map' : 'add_install_help', size(x.size))), fields});
  if (!r) return;
  await api('mods', {action: 'download', ids: [x.content], use: {new: !!r.new, run: !!r.run, replace: update}});
  await reloadAddons();
});

/* ---- on the server ---- */
const nextScripts = (change) => act(async () => { await api('addons', {action: 'next', next: {ai: S.addons.next.ai, interval: S.addons.next.interval, gs: S.addons.next.gs, ...change}}); await loadAddons(); drawView(); }, 'saved');
const startAI = (f) => act(async () => {
  const s = await askScript(f, '', {title: t('ai_start_ask', f.name), ok: t('ai_start'), help: t('ai_start_help')});
  if (s === null) return;
  const r = await api('addons', {action: 'start_ai', script: {name: f.script.name, settings: s}});
  toast(t('ai_started', companyName(r.company))); await loadAddons(); drawView();
});
const useGS = (f) => act(async () => {
  const own = f && f.fixed, help = h('span', {}, t(!f ? 'gs_none_help' : own ? 'gs_own_help' : 'gs_run_help'));
  const s = f && !own ? await askScript(f, '', {title: t('gs_run_ask', f.name), ok: t('gs_run'), help, bad: true}) : await ask({title: f ? t('gs_run_ask', f.name) : t('gs_none_ask'), ok: t(f ? 'gs_run' : 'gs_none'), help, bad: true}) ? '' : null;
  if (s === null) return;
  await api('addons', {action: 'use_gs', script: f ? {name: f.script.name, settings: s} : null}); S.addRun = null;
  toast(t('gs_changed')); await loadAddons(); drawView();
});
const SIDES = [6, 7, 8, 9, 10, 11, 12];
/** Starts a new game on a map. */
const playMap = (f) => act(async () => {
  const guess = (n) => Math.min(11, Math.max(6, Math.floor(Math.log2(Math.max(1, n * 0.75))) + 1)), m = f.map, v = f.setup || {x: m ? guess(m.x) : 9, y: m ? guess(m.y) : 9, turn: 0, height: 30};
  const side = (name, label) => h('label', {class: 'field'}, label, h('select', {name}, SIDES.map((n) => h('option', {value: String(n), selected: n === v[name]}, num(2 ** n)))));
  const fields = f.type === 'heightmap' ? h('div', {class: 'stack', style: {gap: '14px'}}, h('div', {class: 'row pic-options'}, side('x', t('hm_x')), side('y', t('hm_y'))), h('span', {class: 'soft hint'}, (m ? t('hm_image', num(m.x), num(m.y)) + ' ' : '') + t('hm_size_help')),
    h('label', {class: 'field'}, t('hm_turn'), h('select', {name: 'turn'}, h('option', {value: '0', selected: !v.turn}, t('hm_left')), h('option', {value: '1', selected: v.turn === 1}, t('hm_right')))),
    h('label', {class: 'field'}, t('hm_height'), h('input', {type: 'number', name: 'height', min: '1', max: '255', required: true, value: String(v.height)}), h('span', {class: 'soft hint'}, t('hm_height_help')))) : null;
  const r = await ask({title: t('map_start_ask', f.name), ok: t('map_start'), bad: true, help: t(f.type === 'scenario' ? 'map_start_scenario' : 'map_start_heightmap'), fields});
  if (!r) return;
  await api('addons', {action: 'play', key: modKey(f), setup: f.type === 'heightmap' ? {x: +r.x, y: +r.y, turn: +r.turn, height: +r.height} : null});
  toast(t('map_starts')); await loadAddons(); drawView();
});
const removeAddon = (f) => act(async () => {
  if (!await ask({title: t('mod_delete_ask', f.name), help: t(isMapKind(f.type) ? 'add_delete_map' : 'add_delete_script'), ok: t('delete'), bad: true})) return;
  await api('addons', {action: 'delete', key: modKey(f)}); await reloadAddons();
});
function addonFilesPage() {
  const kind = S.addKind, busy = S.mods.busy;
  if (!S.addons) return [h('section', {class: 'sheet'}, h('div', {class: 'empty'}, t('loading')))];
  const list = addonsOf(kind), next = S.addons.next, updates = S.addons.found.filter((u) => u.type === kind), found = S.mods.found;
  const send = () => pick(isMapKind(kind) ? (kind === 'scenario' ? '.scn,.sv0,.ss0,.tar' : '.png,.bmp,.tar') : '.tar', async (file) => {
    await api(`addons/file?type=${kind}&name=${encodeURIComponent(file.name)}`, undefined, {method: 'PUT', body: file}); toast(t('add_uploaded')); await loadAddons(); drawView();
  });
  const check = act(async () => { try { await api('update', {action: 'check', kind: 'mods'}); } finally { await loadMods(); await loadUpdate(); drawView(); } });
  const updateAll = act(async () => {
    const r = await ask({title: t('mod_update_all_ask', updates.length), ok: t('mod_update_all'), help: t('add_update_help', size(updates.reduce((n, u) => n + u.size, 0))), fields: h('ul', {class: 'plain-list'}, updates.map((u) => h('li', {}, `${u.name} – ${t('mod_version', u.version)}`)))});
    if (!r) return;
    await api('mods', {action: 'download', ids: updates.map((u) => u.content), use: {replace: true}}); await reloadAddons();
  });
  const slot = (label, on, toggle, edit) => h('div', {class: 'mod-use'}, h('span', {class: 'switch'}, h('input', {type: 'checkbox', checked: on, disabled: busy, 'aria-label': label, onchange: (e) => { e.target.disabled = true; toggle(e.target.checked); }}), h('span')), h('span', {class: 'grow'}, label),
    on && edit ? h('button', {class: 'btn small icon', type: 'button', title: t('mod_settings'), 'aria-label': `${label}: ${t('mod_settings')}`, onclick: edit}, icon('settings')) : null);
  const uses = (f, u) => {
    const update = u ? button(t('mod_update_to', u.version), installAddon({...u, type: kind, state: 'update'}), 'small go', {disabled: busy}) : null;
    if (isMapKind(kind)) return h('div', {class: 'mod-uses'}, button(t('map_start'), playMap(f), 'small' + (u ? '' : ' go'), {disabled: busy || !S.game.connected}), update);
    if (!f.script) return h('div', {class: 'mod-uses'}, update);
    const name = f.script.name;
    if (kind === 'ai') {
      const i = next.ai.findIndex((s) => s.name === name), many = next.ai.filter((s) => s.name === name).length;
      return h('div', {class: 'mod-uses'}, slot(t('mod_use_new') + (many > 1 ? ` (${many}×)` : ''), i >= 0, (on) => nextScripts({ai: on ? next.ai.concat({name, settings: ''}) : next.ai.filter((s) => s.name !== name)})(), f.script.settings.length ? act(async () => { const s = await askScript(f, next.ai[i].settings, {help: t('add_settings_new')}); if (s !== null) await nextScripts({ai: next.ai.map((x) => (x.name === name ? {...x, settings: s} : x))})(); }) : null),
        button(t('ai_start'), startAI(f), 'small', {disabled: busy || !S.game.connected}), update);
    }
    const on = !!next.gs && next.gs.name === name;
    return h('div', {class: 'mod-uses'}, slot(t('mod_use_new'), on, (v) => nextScripts({gs: v ? {name, settings: ''} : null})(), f.script.settings.length ? act(async () => { const s = await askScript(f, next.gs.settings, {help: t('add_settings_new')}); if (s !== null) await nextScripts({gs: {name, settings: s}})(); }) : null),
      button(t('gs_run'), useGS(f), 'small', {disabled: busy || !S.game.connected}), update);
  };
  const card = (f) => {
    const u = !f.old && updates.find((y) => y.id === f.id);
    return h('li', {class: 'mod-row mod-have'}, h('button', {type: 'button', class: 'mod-open', onclick: () => modDetail({...f, old: false, auto: true}), 'aria-label': `${f.name} – ${t('mod_about')}`}, modPicture({...f, auto: true})),
      h('div', {class: 'grow'}, h('div', {class: 'row'}, h('b', {}, f.name), f.version ? h('span', {class: 'soft'}, t('mod_version', f.version)) : null),
        h('div', {class: 'row'}, h('span', {class: 'tag'}, kindLabel(f)), f.fixed ? h('span', {class: 'tag good'}, t('gs_own')) : f.own ? h('span', {class: 'tag'}, t('add_by_hand')) : null, f.old ? h('span', {class: 'tag'}, t('mod_older')) : null),
        h('div', {class: 'mod-brief', style: {margin: 0}}, f.fixed ? t('gs_own_text') : briefText(f)), h('div', {class: 'soft hint'}, [size(f.size), f.map ? `${num(f.map.x)} × ${num(f.map.y)}` : '', f.script && f.script.settings.length ? t('add_settings_n', f.script.settings.length) : ''].filter(Boolean).join(' · '))),
      uses(f, u),
      h('div', {class: 'mod-last'}, f.fixed ? null : h('button', {class: 'btn small icon', type: 'button', title: t('delete'), 'aria-label': `${t('delete')}: ${f.name}`, disabled: busy, onclick: removeAddon(f)}, icon('trash'))));
  };
  const libs = S.addons.libs[kind];
  return [modLoadBar(), h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_files')), updates.length ? button(t('mod_update_all'), updateAll, 'go', {disabled: busy}) : null, list.length ? button(t('upd_check'), check, '', {disabled: busy}) : null, button(t('mod_upload'), send, '', {disabled: busy})),
    list.length ? h('div', {class: 'pad soft hint'}, updates.length ? h('b', {}, t('mod_updates_n', updates.length)) : found ? t('mod_updates_none') : t('mod_never_checked'), found ? ` ${t(found.auto ? 'upd_checked_auto' : 'upd_checked', when(found.time))}` : '', ' · ', t('mod_plan'), ' ', h('a', {href: '#updates'}, t('updates')), libs ? ` · ${t('add_libs', libs)}` : '') : null,
    list.length ? h('ul', {class: 'mod-list'}, list.map(card)) : h('div', {class: 'empty stack', style: {gap: '14px'}}, h('div', {}, t('add_none_' + kind)), h('div', {}, button(t('mod_open_catalogue'), act(() => openModTab('catalogue')), 'go'))))];
}

/* ---- scripts of new maps ---- */
function newAddonsPage() {
  if (!S.addons) return [h('section', {class: 'sheet'}, h('div', {class: 'empty'}, t('loading')))];
  const next = S.addons.next, kind = S.addKind;
  const about = (f, text) => (f ? (f.script.settings.length ? t('add_changed_n', changedSettings(f.script, text), f.script.settings.length) : t('add_no_settings')) : h('span', {class: 'bad-text'}, t('mod_missing')));
  if (kind === 'gs') {
    const f = next.gs && scriptNamed('gs', next.gs.name);
    return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_new'))), h('div', {class: 'pad stack', style: {gap: '14px'}}, h('div', {class: 'soft'}, t('gs_new_help')),
      h('label', {class: 'field'}, t('gs_script'), h('select', {'data-focus': 'gs-next', onchange: (e) => nextScripts({gs: e.target.value ? {name: e.target.value, settings: ''} : null})()}, h('option', {value: ''}, t('gs_nothing')), scriptsOf('gs').map((x) => h('option', {value: x.script.name, selected: next.gs && next.gs.name === x.script.name}, x.fixed ? t('gs_own_option') : x.name)), next.gs && !f ? h('option', {value: next.gs.name, selected: true}, next.gs.name) : null)),
      next.gs ? h('div', {class: 'row'}, h('span', {class: 'soft grow'}, about(f, next.gs.settings)), f && f.script.settings.length ? button(t('mod_settings'), act(async () => { const s = await askScript(f, next.gs.settings, {help: t('add_settings_new')}); if (s !== null) await nextScripts({gs: {name: next.gs.name, settings: s}})(); })) : null) : null,
      f && f.fixed ? h('div', {class: 'note good'}, t('gs_own_text')) : h('div', {class: 'note'}, t(next.gs ? 'gs_other_note' : 'gs_nothing_note'))))];
  }
  const set = (ai) => nextScripts({ai})(), move = (i, d) => { const v = next.ai.slice(); v.splice(i + d, 0, v.splice(i, 1)[0]); set(v); };
  const small = (ic, label, fn, off) => h('button', {class: 'btn small icon', type: 'button', title: label, 'aria-label': label, disabled: off, onclick: fn}, icon(ic));
  const add = act(async () => {
    const all = scriptsOf('ai');
    if (!all.length) { if (await ask({title: t('mod_nothing'), help: t('add_none_ai'), ok: t('mod_open_catalogue')})) await openModTab('catalogue'); return; }
    const r = await ask({title: t('ai_add'), ok: t('mod_add_ok'), fields: h('div', {class: 'stack', style: {gap: '14px'}}, h('label', {class: 'field'}, t('ai_script'), h('select', {name: 'name'}, all.map((f) => h('option', {value: f.script.name}, f.name)))), h('label', {class: 'field'}, t('ai_count'), h('input', {type: 'number', name: 'count', min: '1', max: '14', value: '1', required: true})))});
    if (r) await set(next.ai.concat(Array.from({length: +r.count}, () => ({name: r.name, settings: ''}))));
  });
  return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_new')), button(t('ai_add'), add, 'go')), h('div', {class: 'pad stack', style: {gap: '14px'}}, h('div', {class: 'soft'}, t('ai_new_help')),
    next.ai.length ? h('label', {class: 'field'}, t('ai_interval'), h('input', {type: 'number', min: '0', max: '500', value: String(next.interval), 'data-focus': 'ai-interval', style: {maxWidth: '160px'}, onchange: (e) => { if (e.target.reportValidity()) nextScripts({interval: +e.target.value})(); }}), h('span', {class: 'soft hint'}, t('ai_interval_help'))) : null),
    next.ai.length ? h('ol', {class: 'mod-list'}, next.ai.map((s, i) => { const f = scriptNamed('ai', s.name); return h('li', {class: 'mod-row'}, h('span', {class: 'soft nr'}, i + 1), h('div', {class: 'grow'}, h('b', {}, s.name), h('div', {class: 'soft hint'}, about(f, s.settings))),
      h('div', {class: 'row nowrap'}, small('up', t('mod_up'), () => move(i, -1), i === 0), small('down', t('mod_down'), () => move(i, 1), i === next.ai.length - 1), small('settings', t('mod_settings'), act(async () => { const v = await askScript(f, s.settings, {help: t('add_settings_new')}); if (v !== null) await set(next.ai.map((x) => (x === s ? {...x, settings: v} : x))); }), !f || !f.script.settings.length), small('close', t('mod_remove'), () => set(next.ai.filter((x) => x !== s))))); })) : h('div', {class: 'empty'}, t('ai_new_none')))];
}

/* ---- scripts of the running game ---- */
function runAddonsPage() {
  if (!S.game.connected) return [offlineNote()];
  if (!S.addons || !S.addRun) return [h('section', {class: 'sheet'}, h('div', {class: 'empty'}, S.addRunError || t('loading')))];
  const kind = S.addKind, busy = S.mods.busy, all = scriptsOf(kind);
  const values = (s) => { const f = s && scriptNamed(kind, s.name), v = readSettings(s && s.settings); return f ? f.script.settings.filter((x) => x.name in v && !x.dev).map((x) => `${x.text || x.name}: ${x.bool ? t(v[x.name] ? 'yes' : 'no') : (new Map(x.values).get(v[x.name]) || num(v[x.name]))}`) : []; };
  const facts = (s) => { const l = values(s); return l.length ? h('details', {}, h('summary', {class: 'soft hint'}, t('mod_settings')), h('ul', {class: 'plain-list soft hint'}, l.map((x) => h('li', {}, x)))) : null; };
  if (kind === 'gs') {
    const g = S.addRun.gs, f = g && scriptNamed('gs', g.name), others = all.filter((x) => !g || x.script.name !== g.name);
    const choose = act(async () => { const r = await ask({title: t('gs_pick'), ok: t('next'), fields: h('label', {class: 'field'}, t('gs_script'), h('select', {name: 'name'}, others.map((x) => h('option', {value: x.script.name}, x.fixed ? t('gs_own_option') : x.name))))}); if (r) await useGS(scriptNamed('gs', r.name))(); });
    return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_run')), others.length ? button(t('gs_change'), choose, '', {disabled: busy}) : null, g ? button(t('gs_none'), useGS(null), '', {disabled: busy}) : null),
      h('div', {class: 'pad stack', style: {gap: '12px'}}, g ? h('div', {class: 'stack', style: {gap: '5px'}}, h('div', {class: 'row'}, h('b', {}, g.name), h('span', {class: 'soft'}, t('mod_version', g.number)), f && f.fixed ? h('span', {class: 'tag good'}, t('gs_own')) : null), facts(g)) : h('div', {}, t('gs_nothing')),
        g && f && f.fixed ? h('div', {class: 'soft'}, t('gs_own_text')) : h('div', {class: 'note'}, t(g ? 'gs_other_note' : 'gs_nothing_note'))))];
  }
  const ais = S.companies.filter((c) => c.ai), free = S.companies.length < 15;
  const stop = (c) => act(async () => { if (!await ask({title: t('ai_stop_ask', c.name), help: t('ai_stop_help'), ok: t('ai_stop'), bad: true})) return; await api('addons', {action: 'stop_ai', company: c.id}); await loadAddons(); drawView(); });
  const start = act(async () => { const r = await ask({title: t('ai_start_pick'), ok: t('next'), fields: h('label', {class: 'field'}, t('ai_script'), h('select', {name: 'name'}, all.map((f) => h('option', {value: f.script.name}, f.name))))}); if (r) await startAI(scriptNamed('ai', r.name))(); });
  return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_run')), all.length ? button(t('ai_start'), start, 'go', {disabled: busy || !free}) : null), h('div', {class: 'pad soft'}, t('ai_run_help'), free ? '' : ' ' + t('ai_full')),
    ais.length ? h('ul', {class: 'mod-list'}, ais.map((c) => { const s = S.addRun.ai[c.id]; return h('li', {class: 'mod-row'}, livery(c), h('div', {class: 'grow'}, h('div', {class: 'row'}, h('b', {}, c.name), s ? h('span', {class: 'tag'}, `${s.name} ${s.number}`) : null), facts(s)), h('div', {class: 'row nowrap'}, button(t('ai_stop'), stop(c), 'small', {disabled: busy}))); }))
      : h('div', {class: 'empty stack', style: {gap: '14px'}}, h('div', {}, t('ai_run_none')), all.length ? null : h('div', {}, button(t('mod_open_catalogue'), act(() => openModTab('catalogue')), 'go'))))];
}
