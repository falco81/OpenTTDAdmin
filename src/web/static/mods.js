'use strict';
/* ---- mods (NewGRF) of the server ---- */
const MOD_TABS = ['files', 'catalogue', 'new', 'run'];
const MOD_STEPS = ['save', 'change', 'test', 'load', 'watch'];
const modKey = (m) => m.id + '|' + m.md5;
const modFile = (m) => S.mods.files.find((f) => modKey(f) === modKey(m));
const modName = (m) => m.name || (modFile(m) || {}).name || m.id;
const modsWorking = () => !!(S.mods && S.mods.job && !['done', 'failed'].includes(S.mods.job.state));
const sameMods = (a, b) => JSON.stringify(a.map((m) => [modKey(m), m.params])) === JSON.stringify(b.map((m) => [modKey(m), m.params]));

async function loadMods() {
  S.addKind = S.addKind || 'newgrf';
  S.mods = await api('mods');
  S.modTab = S.modTab || 'files';
  S.modDraft = S.modDraft || {};
  S.modFilter = S.modFilter || {kind: 'known', region: '', by: '', old: false};
  if (S.update) { S.update.mods.found = S.mods.found && S.addons ? {...S.mods.found, addons: S.addons.found} : S.mods.found; refreshTop(); }
  if (isAddon()) await loadAddons(); else if (S.modTab === 'run') await loadRunningMods();
}
/** Reads mods of the running game with their settings. It saves the game, so it is done only when needed. */
async function loadRunningMods() {
  const loads = S.game.connected && !S.mods.busy ? S.game.loads : null;
  if (loads !== null && (!S.modRun || S.modRun.loads !== loads)) {
    try { S.modRun = {...await api('mods/running'), loads}; S.modRunError = null; } catch (e) { S.modRun = null; S.modRunError = e.message; }
    delete S.modDraft.run;
  }
}
const catQuery = () => { const c = S.modFilter; return `type=${S.addKind}&q=${encodeURIComponent(S.drafts.modSearch || '')}&kind=${c.kind}&region=${encodeURIComponent(c.region)}&by=${c.by}${c.old ? '&old=1' : ''}`; };
async function findMods(from, again) {
  const q = catQuery(), r = await api(`mods/catalogue?${q}&from=${from}${again ? '&again=1' : ''}`);
  if (q !== catQuery()) return;
  if (!r.total && S.modFilter.kind === 'known') { S.modFilter.kind = ''; return findMods(0); }
  S.modCat = from ? {...r, items: S.modCat.items.concat(r.items)} : r;
}
async function openModTab(tab) {
  S.modTab = tab; drawView();
  if (tab !== 'catalogue') await (isAddon() ? loadAddons() : loadMods());
  if (tab === 'catalogue' && !S.modCat) { try { await findMods(0); } catch (e) { S.modCat = {error: e.message, items: []}; } }
  if (S.view === 'mods' && S.modTab === tab) drawView();
}

/* ---- settings of one mod ---- */
const paramGet = (list, s) => (s.nr < list.length ? Math.floor(list[s.nr] / 2 ** s.bit) % 2 ** s.bits : 0); // the game takes missing values as zero
function paramsWith(old, settings, values) {
  const out = old.slice();
  for (const s of settings) while (out.length <= s.nr) out.push(0);
  settings.forEach((s, i) => { const was = Math.floor(out[s.nr] / 2 ** s.bit) % 2 ** s.bits; out[s.nr] += (values[i] - was) * 2 ** s.bit; });
  return out;
}
async function editMod(m, use) {
  const f = modFile(m), settings = f ? f.settings || [] : [];
  let fields;
  if (settings.length) {
    const reset = button(t('mod_defaults'), () => settings.forEach((s, i) => { const e = fields[1].querySelector(`[name=p${i}]`); if (s.bool) e.checked = !!s.def; else e.value = s.def; }), 'small');
    fields = [h('div', {}, reset), h('div', {class: 'stack', style: {gap: '18px'}}, settings.map((s, i) => {
      const v = paramGet(m.params, s), hint = s.text ? h('span', {class: 'soft hint'}, s.text) : null, name = s.name || t('mod_param', s.nr + 1);
      if (s.bool) return h('div', {class: 'field'}, h('label', {class: 'row', style: {justifyContent: 'flex-start'}}, h('input', {type: 'checkbox', name: 'p' + i, checked: !!v}), name), hint);
      const all = s.values && s.values.length && s.max - s.min < 200 && s.values.length >= s.max - s.min + 1;
      const input = all ? h('select', {name: 'p' + i}, s.values.map(([n, text]) => h('option', {value: String(n), selected: n === v}, text))) : h('input', {type: 'number', name: 'p' + i, min: String(s.min), max: String(s.max), step: '1', required: true, value: String(v)});
      return h('label', {class: 'field'}, name, input, all ? null : h('span', {class: 'soft hint'}, t('mod_range', num(s.min), num(s.max)) + (s.values || []).map(([n, text]) => ` · ${n} = ${text}`).join('')), hint);
    }))];
  } else fields = h('label', {class: 'field'}, t('mod_raw'), h('input', {name: 'raw', pattern: '[0-9 ]*', value: m.params.join(' ')}), h('span', {class: 'soft hint'}, t('mod_raw_help')));
  const r = await ask({title: modName(m), ok: t('mod_use'), wide: settings.length > 4, fields, check: (d) => (d.raw && d.raw.split(/\s+/).some((x) => +x > 4294967295) ? t('e_bad_value') : null)});
  if (!r) return;
  use(settings.length ? paramsWith(m.params, settings, settings.map((s, i) => (s.bool ? (r['p' + i] ? 1 : 0) : +r['p' + i]))) : (r.raw || '').split(/\s+/).filter(Boolean).map(Number));
}

/* ---- a list of mods with its order ---- */
async function pickMods(list, use) {
  const free = S.mods.files.filter((f) => !f.bad && !list.some((m) => m.id === f.id));
  if (!free.length) { if (await ask({title: t('mod_nothing'), help: t('mod_nothing_help'), ok: t('mod_open_catalogue')})) await openModTab('catalogue'); return; }
  const rows = free.map((f, i) => h('label', {class: 'mod-pick'}, h('input', {type: 'checkbox', name: 'm' + i}), h('span', {}, h('b', {}, f.name), h('span', {class: 'soft'}, ' ' + t('mod_version', f.version)))));
  const search = h('input', {type: 'search', placeholder: t('mod_find'), 'aria-label': t('mod_find'), oninput: () => rows.forEach((r, i) => { r.hidden = !free[i].name.toLowerCase().includes(search.value.toLowerCase()); }), onkeydown: (e) => { if (e.key === 'Enter') e.preventDefault(); }});
  const r = await ask({title: t('mod_add'), ok: t('mod_add_ok'), fields: [free.length > 8 ? search : null, h('div', {class: 'mod-picks'}, rows)]});
  if (!r) return;
  const seen = new Set();
  use(list.concat(free.filter((f, i) => r['m' + i] && !seen.has(f.id) && seen.add(f.id)).map((f) => ({id: f.id, md5: f.md5, name: f.name, params: f.params}))));
}
function modList(kind, base, uses) {
  const list = S.modDraft[kind] || base, locked = S.mods.busy;
  const set = (v) => { S.modDraft[kind] = v; if (sameMods(v, base)) delete S.modDraft[kind]; drawView(); };
  const move = (i, d) => { const v = list.slice(); v.splice(i + d, 0, v.splice(i, 1)[0]); set(v); };
  const small = (ic, label, fn, off) => h('button', {class: 'btn small icon', type: 'button', title: label, 'aria-label': label, disabled: off || locked, onclick: fn}, icon(ic));
  const row = (m, i) => {
    const f = modFile(m), newer = S.mods.files.find((x) => x.id === m.id && f && x.version > f.version), used = uses && uses[m.id];
    const problems = (m.errors || []).concat(m.missing || !f ? [t('mod_missing')] : []);
    return h('li', {class: 'mod-row'}, h('span', {class: 'soft nr'}, i + 1),
      h('div', {class: 'grow'}, h('div', {class: 'row'}, h('b', {}, modName(m)), f ? h('span', {class: 'soft'}, t('mod_version', f.version)) : null, f && f.official === false ? h('span', {class: 'tag warn', title: t('mod_foreign_help')}, t('mod_foreign')) : null, used ? h('span', {class: 'tag'}, t('mod_in_use')) : null),
        problems.map((p) => h('div', {class: 'bad-text'}, p)),
        newer ? h('div', {}, button(t('mod_switch', newer.version), () => { const v = list.slice(); v[i] = {id: newer.id, md5: newer.md5, name: newer.name, params: m.params}; set(v); }, 'small', {disabled: locked})) : null),
      h('div', {class: 'row nowrap'}, small('up', t('mod_up'), () => move(i, -1), i === 0), small('down', t('mod_down'), () => move(i, 1), i === list.length - 1),
        small('settings', t('mod_settings'), act(() => editMod(m, (p) => { const v = list.slice(); v[i] = {...m, params: p, errors: null}; set(v); })), !f || !((f.settings || []).length || f.paramCount || m.params.length)),
        small('close', t('mod_remove'), () => set(list.filter((x) => x !== m)))));
  };
  return {list, changed: !!S.modDraft[kind], body: list.length ? h('ol', {class: 'mod-list'}, list.map(row)) : h('div', {class: 'empty'}, t('mod_none')), add: button(t('mod_add'), act(() => pickMods(list, set)), '', {disabled: locked}), drop: () => { delete S.modDraft[kind]; drawView(); }};
}

/* ---- pages ---- */
async function saveNext(list) {
  const r = await api('mods', {action: 'next', mods: list}), wrong = (r.result || []).filter((m) => m.bad || (m.errors || []).length);
  delete S.modDraft.new; await loadMods();
  S.modWrong = Object.fromEntries(wrong.map((m) => [modKey(m), (m.errors || []).length ? m.errors : [t('mod_off')]]));
  S.mods.next.forEach((m) => { if (S.modWrong[modKey(m)]) m.errors = S.modWrong[modKey(m)]; });
  drawView(); toast(t(wrong.length ? 'mod_saved_wrong' : 'mod_saved'), wrong.length > 0);
}
function newModsPage() {
  const l = modList('new', S.mods.next);
  return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_new')), l.add), h('div', {class: 'pad soft'}, t('mod_new_help')), l.body,
    h('div', {class: 'pad row'}, button(t('save'), act(async () => {
      await saveNext(l.list);
    }), 'go', {disabled: !l.changed || S.mods.busy}), l.changed ? button(t('mod_revert'), l.drop) : null, l.changed ? h('span', {class: 'soft'}, t('mod_unsaved')) : null))];
}
function modProgress(j) {
  const at = MOD_STEPS.indexOf(j.state);
  return h('section', {class: 'sheet'}, h('div', {class: 'pad progress'}, h('div', {class: 'row', role: 'status'}, h('b', {class: 'grow'}, t(j.state === 'back' ? 'mod_back' : 'mod_changing')), at < 0 ? null : h('span', {class: 'soft'}, t('upd_step', at + 1, MOD_STEPS.length, t('mod_step_' + j.state)))),
    at < 0 ? h('div', {class: 'busy-bar'}, h('i', {style: {width: '60%'}})) : h('ol', {class: 'steps', style: {gridTemplateColumns: `repeat(${MOD_STEPS.length}, minmax(0, 1fr))`}}, MOD_STEPS.map((s, i) => h('li', {class: i < at ? 'done' : i === at ? 'now' : null, 'aria-current': i === at ? 'step' : null}, h('span', {class: 'dot', 'aria-hidden': 'true'}, i < at ? icon('check') : String(i + 1)), h('span', {}, t('mod_step_' + s))))),
    h('div', {class: 'soft hint'}, t('mod_wait'))));
}
/** Asks and changes mods of the running game. Returns whether it was started. */
async function changeRunning(list) {
  const gone = S.modRun.mods.filter((m) => !list.some((x) => modKey(x) === modKey(m)) && (S.modRun.uses || {})[m.id]);
  const foreign = list.filter((m) => (modFile(m) || {}).official === false);
  const what = (u) => Object.entries(u).map(([k, n]) => `${t('mod_use_' + k)}: ${num(n)}`).join(', ');
  const help = h('div', {class: 'stack', style: {gap: '10px'}}, h('span', {}, t('mod_change_help')), gone.length ? h('div', {class: 'note bad'}, h('b', {}, t('mod_lose')), gone.map((m) => h('div', {}, `${modName(m)} – ${what(S.modRun.uses[m.id])}`))) : null, foreign.length ? h('div', {class: 'note'}, t('mod_foreign_ask', foreign.map(modName).join(', '))) : null);
  if (!await ask({title: t('mod_change_ask'), help, ok: t('mod_change'), bad: true})) return false;
  await api('mods', {action: 'change', mods: list});
  delete S.modDraft.run; S.modRun = null; await loadMods(); drawView();
  return true;
}
function runModsPage() {
  if (modsWorking()) return [modProgress(S.mods.job)];
  const j = S.mods.job, last = !j ? null : j.state === 'done' ? h('div', {class: 'note good'}, `${t('mod_done')} · ${when(j.time)}`) : h('div', {class: 'note bad'}, h('b', {}, `${t('mod_failed')} · ${when(j.time)}`), h('div', {}, errorText(j)), h('div', {}, t(j.back ? 'mod_went_back' : j.error === 'mods_back' ? 'mod_not_back' : 'mod_untouched')));
  if (!S.game.connected) return [last, offlineNote()];
  if (!S.modRun) return [last, h('section', {class: 'sheet'}, h('div', {class: 'empty'}, S.modRunError || t('loading')))];
  const l = modList('run', S.modRun.mods, S.modRun.uses);
  const change = act(() => changeRunning(l.list));
  return [last, h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_run'), ' ', h('span', {class: 'tag warn'}, t('mod_experimental'))), S.mods.sameVersion ? l.add : null),
    h('div', {class: 'pad'}, S.mods.sameVersion ? h('div', {class: 'soft'}, t('mod_run_help')) : h('div', {class: 'note'}, t('e_mods_version') + ' ' + S.mods.clientVersion)), l.body,
    h('div', {class: 'pad row'}, button(t('mod_change'), change, 'go', {disabled: !l.changed || S.mods.busy || !S.mods.sameVersion}), l.changed ? button(t('mod_revert'), l.drop) : null, l.changed ? h('span', {class: 'soft'}, t('mod_unsaved_run')) : null))];
}
function modLoadBar() {
  const l = S.mods.load;
  if (!l) return null;
  if (l.end) return l.error ? h('div', {class: 'note bad'}, `${t('mod_load_failed')} ${errorText(l)}`) : null;
  return h('section', {class: 'sheet'}, h('div', {class: 'pad stack', style: {gap: '8px'}}, h('div', {class: 'row', role: 'status'}, h('b', {class: 'grow'}, t('mod_loading', l.name || '')), h('span', {class: 'soft'}, t('bk_step', Math.min(l.done + 1, Math.max(1, l.whole)), Math.max(1, l.whole)))), h('div', {class: 'busy-bar'}, h('i', {style: {width: `${Math.max(6, l.done / Math.max(1, l.whole) * 100)}%`}}))));
}
/* ---- pictures ---- */
const MOD_KINDS = ['trains', 'road', 'aircraft', 'ships', 'mixed', 'rails', 'stations', 'roads', 'bridges', 'docks', 'industry', 'towns', 'objects', 'landscape', 'names', 'gui', 'other'];
const KIND_ICONS = {
  all: 'M4 4h6.500v6.500H4zM13.500 4H20v6.500h-6.500zM4 13.500h6.500V20H4zM13.500 13.500H20V20h-6.500z', known: 'M12 3.500l2.600 5.400 5.900.8-4.300 4.100 1 5.900L12 16.900l-5.200 2.800 1-5.900L3.500 9.700l5.900-.8z',
  trains: 'M7 4h10a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM5 11h14M12 4v7M8.500 14h.01M15.500 14h.01M8 17l-2 3M16 17l2 3',
  road: 'M3 6h11v10H3zM14 9h4l3 3.500V16h-7zM5 17.500a2 2 0 1 0 4 0 2 2 0 0 0-4 0M15 17.500a2 2 0 1 0 4 0 2 2 0 0 0-4 0', aircraft: 'M12 3c1 0 1.500 1.500 1.500 3v3.500L21 14v2l-7.500-2.500V18l2.500 2v1l-4-1-4 1v-1l2.500-2v-4.500L3 16v-2l7.500-4.500V6c0-1.500.500-3 1.500-3z',
  ships: 'M4 13h16l-2.500 5h-11zM7 13V8h8l2 5M10 8V4M3 21c2 0 2-1 4.500-1s2.500 1 4.500 1 2-1 4.500-1 2.500 1 4.500 1', mixed: 'M3 5h8v7H3zM13 8h8v7h-8zM3 16h8M5 12v1M9 12v1M15 15v1.500M19 15v1.500M3 20h18',
  rails: 'M8 3 5 21M16 3l3 18M7.300 7h9.400M6.700 11h10.600M6 15h12M5.300 19h13.400', stations: 'M3 9l9-5 9 5M5 9v9M19 9v9M3 18h18M9 18v-5h6v5M3 21h18', roads: 'M8 3 4 21M16 3l4 18M12 4v3M12 10.500v3M12 17v3', bridges: 'M3 9h18M3 9v9M21 9v9M3 18c0-8 18-8 18 0M8 9v4M12 9v3M16 9v4',
  docks: 'M12 7v13M12 7a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM8 10.500h8M4.500 13c0 4.500 3.500 7 7.500 7s7.500-2.500 7.500-7', industry: 'M3 20V10l5 3.500V10l5 3.500V4h4l1 16zM3 20h18M7 17h.01M11 17h.01M15 17h.01', towns: 'M4 20V9l5-4 5 4v11M14 20v-9h6v9M3 20h18M7.500 11h3M7.500 15h3M17 14v.01M17 17v.01',
  objects: 'M12 3v4M9 21l1.500-14h3L15 21M7 21h10M10 12h4M5 7c1.500-2 1.500-3 0-4.500M19 7c-1.500-2-1.500-3 0-4.500', landscape: 'M3 19l6-11 4 7 2.500-4L21 19zM17 7a2 2 0 1 0 0-4 2 2 0 0 0 0 4z', names: 'M4 5h16v8H4zM8 9h8M11 13v8M13 13v8', gui: 'M3 5h18v14H3zM3 9h18M6 7h.01M9 7h.01M7 13h5M7 16h8', other: 'M12 3l8 4.500v9L12 21l-8-4.500v-9zM4 7.500l8 4.500 8-4.500M12 12v9'
};
function modKindIcon(kind) {
  const NS = 'http://www.w3.org/2000/svg', s = document.createElementNS(NS, 'svg'), p = document.createElementNS(NS, 'path');
  s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('aria-hidden', 'true'); p.setAttribute('d', KIND_ICONS[kind] || KIND_ICONS.other); s.append(p); return s;
}
let pictureWatch = null;
/** Pictures are drawn by the server only for mods that somebody looks at. */
function watchPictures() {
  if (pictureWatch) pictureWatch.disconnect();
  const asked = S.modAsked = S.modAsked || {};
  pictureWatch = new IntersectionObserver((list) => { for (const e of list) if (e.isIntersecting) { pictureWatch.unobserve(e.target); const k = e.target.dataset.mod; if (Date.now() - (asked[k] || 0) > 30000) { asked[k] = Date.now(); wantPicture(k); } } }, {rootMargin: '150px'});
}
async function wantPicture(key, force) {
  try { const r = await fetch(`api/mods/picture?key=${encodeURIComponent(key)}${force ? '&force=1' : ''}`); if (r.status === 200) EVENTS.modpicture({key, state: 'yes'}); else if (r.status === 204) EVENTS.modpicture({key, state: 'none'}); } catch (e) { /* the picture is optional */ }
}
/** A picture of what is in the mod, or an icon of its category until there is one. */
function modPicture(x, large) {
  const key = modKey(x), wait = !x.picture && (x.auto !== false || large);
  if (x.type === 'ai' || x.type === 'gs') return scriptCover(x, large);
  const box = h('div', {class: 'mod-pic k-' + (x.kind || 'other') + (large ? ' large' : ''), 'data-mod': key}, x.picture === 'yes' ? h('img', {src: `api/mods/picture?key=${encodeURIComponent(key)}${large ? '&large=1' : ''}`, alt: '', loading: 'lazy'}) : modKindIcon(x.kind), wait ? h('span', {class: 'pic-wait'}, t('mod_pic_wait')) : x.picture === 'none' ? h('span', {class: 'pic-wait'}, t(isMapKind(x.type) ? 'add_pic_none' : 'mod_pic_none')) : null);
  box.modInfo = x; box.modLarge = large;
  if (!x.picture && large) wantPicture(key, true); else if (wait && pictureWatch) pictureWatch.observe(box);
  return box;
}

/* ---- the catalogue ---- */
let regionCodes = null;
/** Names of regions in the catalogue are English; the browser knows them in Czech. */
function regionName(r) {
  if (!regionCodes) {
    regionCodes = {};
    const en = new Intl.DisplayNames('en', {type: 'region', fallback: 'none'}), A = [...'ABCDEFGHIJKLMNOPQRSTUVWXYZ'];
    const codes = [...A.flatMap((a) => A.map((b) => a + b)), ...Array.from({length: 420}, (_, i) => String(i + 1).padStart(3, '0'))];
    for (const c of codes) { try { const n = en.of(c); if (n && !regionCodes[n.toLowerCase()]) regionCodes[n.toLowerCase()] = c; } catch (e) { /* not a region */ } }
    Object.assign(regionCodes, {'czech republic': 'CZ', 'united states of america': 'US', 'korea, republic of': 'KR', 'russian federation': 'RU', "korea, democratic people's republic of": 'KP', 'republic of korea': 'KR', "democratic people's republic of korea": 'KP', turkey: 'TR', 'viet nam': 'VN', 'united kingdom of great britain and northern ireland': 'GB'});
  }
  const own = {africa: 'Afrika', americas: 'Amerika', asia: 'Asie', 'australia and new zealand': 'Austrálie a Nový Zéland', caribbean: 'Karibik', 'central america': 'Střední Amerika', 'central asia': 'Střední Asie', 'eastern asia': 'Východní Asie', 'eastern europe': 'Východní Evropa', europe: 'Evropa', 'northern africa': 'Severní Afrika', 'northern america': 'Severní Amerika', 'northern europe': 'Severní Evropa', oceania: 'Oceánie', 'south america': 'Jižní Amerika', 'south-eastern asia': 'Jihovýchodní Asie', 'southern asia': 'Jižní Asie', 'southern europe': 'Jižní Evropa', 'western asia': 'Západní Asie', 'western europe': 'Západní Evropa', world: 'Celý svět',
    england: 'Anglie', scotland: 'Skotsko', 'northern ireland': 'Severní Irsko', london: 'Londýn', paris: 'Paříž', berlin: 'Berlín', moskva: 'Moskva', tokyo: 'Tokio', bayern: 'Bavorsko'}[r];
  if (LANG === 'cs' && own) return own;
  if (regionCodes[r]) return new Intl.DisplayNames(locale(), {type: 'region'}).of(regionCodes[r]);
  return r.replace(/(^|[\s-])\p{L}/gu, (c) => c.toUpperCase());
}
const modTraits = (x) => (x.tags || []).filter((g) => ['32bpp', 'has-high-res', 'has-sound-effects'].includes(g)).map((g) => h('span', {class: 'tag'}, t('mod_trait_' + g)));
const stateTag = (x) => (x.state === 'have' ? h('span', {class: 'tag good'}, t('mod_have')) : x.state === 'update' ? h('span', {class: 'tag warn'}, t('mod_newer')) : null);
/** Downloads a mod with everything it needs and switches it on. */
const installMod = (x) => act(async () => {
  const update = x.state === 'update', can = S.game.connected && S.mods.sameVersion;
  const on = update && (S.mods.running || []).some((k) => k.startsWith(x.id));
  const r = await ask({title: t(update ? 'mod_update_ask' : 'mod_install_ask', x.name), ok: t(update ? 'mod_update' : 'mod_install'), help: h('span', {}, t(update ? 'mod_update_help' : 'mod_install_help', size(x.size))), fields: h('div', {class: 'stack', style: {gap: '12px'}},
    update ? null : h('label', {class: 'mod-pick'}, h('input', {type: 'checkbox', name: 'new', checked: true}), h('span', {}, h('b', {}, t('mod_use_new')), h('span', {class: 'soft hint block'}, t('mod_use_new_help')))),
    update && !on ? null : h('label', {class: 'mod-pick'}, h('input', {type: 'checkbox', name: 'run', disabled: !can}), h('span', {}, h('b', {}, t('mod_use_run')), ' ', h('span', {class: 'tag warn'}, t('mod_experimental')), h('span', {class: 'soft hint block'}, can ? t('mod_use_run_help') : S.game.connected ? t('e_mods_version') + ' ' + S.mods.clientVersion : t('gup_offline_short')))))});
  if (!r) return;
  await api('mods', {action: 'download', ids: [x.content], use: {new: update || !!r.new, run: !!r.run, replace: update}});
  await loadMods(); drawView();
});
const modAction = (x, cls = 'small') => (x.state === 'have' ? button(t('mod_manage'), act(() => openModTab('files')), cls) : button(t(x.state === 'update' ? 'mod_update' : 'mod_install'), (isAddon(x.type) ? installAddon : installMod)(x), cls + ' go', {disabled: S.mods.busy}));
async function modDetail(x) {
  const d = h('dialog', {class: 'wide mod-detail', 'aria-label': x.name});
  const close = () => d.close();
  d.append(h('form', {method: 'dialog'},
    h('div', {class: 'detail-head'}, modPicture(x, true), h('button', {class: 'icon detail-close', type: 'button', title: t('close'), 'aria-label': t('close'), onclick: close}, icon('close'))),
    h('div', {class: 'detail-title'}, h('h2', {}, x.name), h('div', {class: 'soft'}, [t('mod_version', x.version), size(x.size), x.id].join(' · ')),
      h('div', {class: 'detail-tags'}, h('span', {class: 'tag'}, kindLabel(x)), modTraits(x), (x.regions || []).map((r) => h('span', {class: 'tag'}, regionName(r))), stateTag(x), x.old ? h('span', {class: 'tag bad'}, t('mod_old')) : null)),
    addonFacts(x), authorText(x),
    h('div', {class: 'row detail-foot'}, h('button', {class: 'btn', type: 'button', onclick: close}, t('close')), x.content ? h('span', {onclick: (e) => { if (e.target.closest('button')) close(); }}, modAction(x, '')) : null)));
  document.body.append(d);
  d.onclose = () => d.remove();
  d.showModal();
}
function modCard(x) {
  return h('li', {class: 'mod-card'}, h('button', {type: 'button', class: 'mod-open', 'data-focus': 'mod' + modKey(x), onclick: () => modDetail(x), 'aria-label': `${x.name} – ${t('mod_about')}`}, modPicture(x), h('b', {}, x.name), h('span', {class: 'soft hint'}, `${kindLabel(x)}${x.regions && x.regions.length ? ' · ' + x.regions.slice(0, 2).map(regionName).join(', ') : ''}`), h('span', {class: 'mod-brief'}, briefText(x))),
    h('div', {class: 'row nowrap mod-foot'}, h('span', {class: 'soft hint grow'}, size(x.size)), x.old ? h('span', {class: 'tag bad'}, t('mod_old')) : null, stateTag(x), modAction(x)));
}
/* ---- pictures of the whole catalogue ---- */
const picturesRun = () => !!(S.modPics && S.modPics.run && ['list', 'draw'].includes(S.modPics.run.state));
async function loadPictures() { try { S.modPics = await api('mods/pictures'); } catch (e) { S.modPics = {error: e.message}; } }
const picturesCount = (r) => t('pic_counts', num(r.made), num(r.none), num(r.failed));
function picturesProgress(r) {
  const part = r.state === 'draw' && r.whole ? r.done / r.whole : 0, left = part > 0.02 ? (Date.now() - new Date(r.start)) * (1 / part - 1) / 1000 : 0;
  return h('div', {class: 'stack', id: 'pic-progress', style: {gap: '7px'}},
    h('div', {class: 'row nowrap'}, h('b', {class: 'grow pic-now'}, r.state === 'list' ? t('pic_listing') : r.name ? t('pic_drawing', r.name) : t('working')), r.whole ? h('span', {class: 'soft num'}, `${num(r.done)} / ${num(r.whole)} · ${Math.floor(part * 100)} %`) : null),
    h('div', {class: 'busy-bar', role: 'progressbar', 'aria-label': t('pic_title'), 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(Math.floor(part * 100))}, h('i', {style: {width: `${Math.max(2, part * 100)}%`}})),
    h('div', {class: 'soft hint'}, picturesCount(r), r.total ? ` · ${size(r.bytes)} / ${size(r.total)}` : '', left ? ' · ' + t('pic_left', duration(left + 59)) : ''));
}
function picturesPanel() {
  const p = S.modPics, run = p && p.run, busy = picturesRun();
  const head = h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('pic_title')), busy ? button(t('pic_stop'), act(async () => { await api('mods/pictures', {action: 'stop'}); await loadPictures(); drawView(); }), '', {'data-focus': 'pic-stop'}) : null);
  if (!p) return h('section', {class: 'sheet'}, head, h('div', {class: 'empty'}, t('loading')));
  if (p.error) return h('section', {class: 'sheet'}, head, h('div', {class: 'pad'}, h('div', {class: 'note bad'}, p.error)));
  const o = p.options, parts = o.what.map((k) => p.parts[k]), sum = (key) => parts.reduce((n, x) => n + x[key], 0), sums = parts.map((x) => (o.again ? x.again : x.missing));
  const list = (p.parts.newgrf.missing).map((x, i) => ({limit: x.limit, count: sums.reduce((n, s) => n + s[i].count, 0), bytes: sums.reduce((n, s) => n + s[i].bytes, 0)})), now = list.find((x) => x.limit === o.limit) || list[0];
  const save = (change) => act(async () => { Object.assign(o, change); await api('mods/pictures', {action: 'options', ...o}); drawView(); })();
  const last = !run || busy ? null : h('div', {class: run.state === 'failed' ? 'note bad' : 'soft hint'}, `${t('pic_' + run.state)} ${when(run.end)}${run.auto ? ', ' + t('pic_auto') : ''}. ${picturesCount(run)}`, run.error ? h('div', {}, errorText(run)) : null);
  return h('section', {class: 'sheet'}, head, h('div', {class: 'pad stack', style: {gap: '14px'}},
    h('div', {}, busy ? null : h('b', {}, t('pic_have', num(sum('drawn')), num(sum('all')))), sum('none') && !busy ? h('span', {class: 'soft'}, ' · ' + t('pic_none', num(sum('none')))) : null, h('div', {class: 'soft hint'}, t('pic_help'))),
    busy ? picturesProgress(run) : [
      h('fieldset', {class: 'field pic-what'}, h('legend', {}, t('pic_what')), ADD_KINDS.filter((k) => p.parts[k]).map((k) => [k, p.parts[k]]).map(([k, x]) => h('label', {class: 'pic-kind'}, h('span', {class: 'switch'}, h('input', {type: 'checkbox', checked: o.what.includes(k), 'data-focus': 'pic-' + k, onchange: (e) => { const w = Object.keys(p.parts).filter((y) => (y === k ? e.target.checked : o.what.includes(y))); if (w.length) save({what: w}); else e.target.checked = true; }}), h('span')), modKindIcon(ADD_ICONS[k]), h('span', {class: 'grow'}, h('b', {}, t('add_' + k)), h('span', {class: 'soft hint block'}, t('pic_part', num(x.drawn), num(x.all))))))),
      h('div', {class: 'row pic-options'}, h('label', {class: 'field'}, t('pic_limit'), h('select', {'data-focus': 'pic-limit', onchange: (e) => save({limit: +e.target.value})}, list.map((x) => h('option', {value: String(x.limit), selected: x.limit === o.limit}, `${x.limit ? t('pic_up_to', x.limit) : t('pic_any')} – ${t('pic_missing', num(x.count), size(x.bytes))}`)))),
        button(t('pic_start'), act(async () => { await api('mods/pictures', {action: 'start', ...o}); await loadPictures(); drawView(); }), 'go', {disabled: !now.count, 'data-focus': 'pic-start'})),
      h('label', {class: 'row', style: {justifyContent: 'flex-start', flexWrap: 'nowrap'}}, h('input', {type: 'checkbox', checked: o.again, 'data-focus': 'pic-again', onchange: (e) => save({again: e.target.checked})}), t('pic_again')),
      now.count ? null : h('div', {class: 'soft'}, t('pic_all_done'))],
    last,
    S.update ? h('div', {class: 'stack', style: {gap: '6px'}}, planRow('pictures'), h('div', {class: 'soft hint'}, t('pic_plan_help'), ' ', t('plan_zone', S.update.now, S.update.zone))) : null));
}
EVENTS.modpictures = (r) => {
  if (!S.modPics || !S.modPics.options) return;
  const was = picturesRun(); S.modPics.run = r;
  if (S.view !== 'updates') return;
  const at = $('pic-progress');
  if (picturesRun() && was && at) { at.replaceWith(picturesProgress(r)); return; }
  loadPictures().then(() => { if (S.view === 'updates') refreshView(); });
};
let searchTimer = null;
function cataloguePage() {
  const c = S.modCat, f = S.modFilter;
  const again = act(async () => { await findMods(0); drawView(); });
  const set = (change) => act(async () => { Object.assign(f, change); await findMods(0); drawView(); })();
  const later = (e) => { S.drafts.modSearch = e.target.value; if (e.target.value.trim() && f.kind === 'known') f.kind = ''; clearTimeout(searchTimer); searchTimer = setTimeout(async () => {
    try { await findMods(0); } catch (err) { report(err); return; }
    if (S.view !== 'mods' || S.modTab !== 'catalogue') return;
    const at = document.activeElement && document.activeElement.id === 'mod-search' ? document.activeElement.selectionStart : null;
    drawView();
    if (at !== null) { const i = $('mod-search'); i.focus(); i.setSelectionRange(at, at); }
  }, 300); };
  const input = draft('modSearch', {type: 'search', id: 'mod-search', placeholder: t('mod_search'), 'aria-label': t('mod_search'), autocomplete: 'off', oninput: later});
  if (!c) return [modLoadBar(), h('section', {class: 'sheet'}, h('div', {class: 'empty'}, t('loading')))];
  if (c.error) return [modLoadBar(), h('section', {class: 'sheet'}, h('div', {class: 'pad stack', style: {gap: '12px'}}, h('div', {class: 'note bad'}, c.error), h('div', {}, button(t('mod_again'), act(async () => { S.modCat = null; await openModTab('catalogue'); })))))];
  const kinds = [...(isMapKind(S.addKind) ? [] : ['known']), '', ...kindsOf(S.addKind)].filter((k) => k === f.kind || !k || c.kinds[k]);
  const regions = Object.entries(c.regions).map(([r, n]) => [r, regionName(r), n]).sort((a, b) => a[1].localeCompare(b[1], locale()));
  if (f.region && !c.regions[f.region]) regions.unshift([f.region, regionName(f.region), 0]);
  return [modLoadBar(), h('div', {class: 'set mod-cat'},
    h('div', {class: 'stack side', style: {gap: '12px'}}, h('form', {onsubmit: again}, input),
      h('div', {class: 'cats mod-kinds'}, kinds.map((k) => h('button', {type: 'button', 'aria-pressed': String(k === f.kind), 'data-focus': 'kind-' + k, onclick: () => { $('main').scrollTop = 0; set({kind: k}); }}, modKindIcon(k || 'all'), h('span', {class: 'grow'}, !k && isAddon() ? t('add_all') : kindLabel({type: S.addKind, kind: k || 'all'})), h('span', {class: 'soft hint'}, num(c.kinds[k || 'all'] || 0)))))),
    h('div', {class: 'stack', style: {gap: '14px'}},
      h('div', {class: 'row mod-bar'}, h('div', {class: 'grow'}, h('b', {}, t(isAddon() ? 'add_found_n' : 'mod_found_n', num(c.total))), h('div', {class: 'soft hint'}, t(isAddon() ? 'add_only_for' : 'mod_only_for', c.version))),
        S.addKind === 'ai' || S.addKind === 'gs' ? null : h('select', {'aria-label': t('mod_region'), 'data-focus': 'mod-region', onchange: (e) => set({region: e.target.value})}, h('option', {value: ''}, t('mod_region_all')), regions.map(([r, name, n]) => h('option', {value: r, selected: r === f.region}, `${name} (${n})`))),
        h('select', {'aria-label': t('mod_sort'), 'data-focus': 'mod-sort', onchange: (e) => set({by: e.target.value})}, ['', 'name', 'size'].map((k) => h('option', {value: k, selected: k === f.by}, t('mod_by_' + (k || 'best'))))),
        h('label', {class: 'row nowrap'}, h('input', {type: 'checkbox', checked: f.old, 'data-focus': 'mod-old', onchange: (e) => set({old: e.target.checked})}), t('mod_show_old'))),
      c.items.length ? h('ul', {class: 'mod-cards'}, c.items.map(modCard)) : h('div', {class: 'sheet empty'}, t('mod_not_found')),
      c.items.length < c.total ? h('div', {class: 'row', style: {justifyContent: 'center'}}, button(t('mod_more'), act(async () => { await findMods(c.items.length); drawView(); }))) : null))];
}
const modLink = (url) => (/^https?:\/\//.test(url || '') ? h('a', {href: url, target: '_blank', rel: 'noopener noreferrer'}, url) : null);

/* ---- mods on the server ---- */
const modInfo = (f) => ({...f, kind: f.kind || 'other', regions: f.regions || [], auto: true});
const canSet = (f) => !!((f.settings || []).length || f.paramCount);
async function switchRunning(f, on, edit) {
  await loadRunningMods();
  if (!S.modRun) throw new ApiError(S.modRunError || t('gup_offline_short'));
  const now = S.modRun.mods, had = now.find((m) => m.id === f.id);
  if (edit) { await editMod(had, (p) => act(() => changeRunning(now.map((m) => (m === had ? {...m, params: p} : m))))()); return; }
  const mine = {id: f.id, md5: f.md5, name: f.name, params: had ? had.params : null};
  await changeRunning(!on ? now.filter((m) => m.id !== f.id) : had ? now.map((m) => (m === had ? mine : m)) : now.concat(mine));
}
async function switchNew(f, on) {
  const now = S.mods.next, had = now.find((m) => m.id === f.id), mine = {id: f.id, md5: f.md5, name: f.name, params: had ? had.params : null};
  await saveNext(!on ? now.filter((m) => m.id !== f.id) : had ? now.map((m) => (m === had ? mine : m)) : now.concat(mine));
}
function filesPage() {
  const send = () => pick('.grf,.tar,.zip', async (f) => {
    const r = await api('mods/file?name=' + encodeURIComponent(f.name), undefined, {method: 'PUT', body: f});
    toast(t('mod_uploaded', r.added)); await loadMods(); drawView();
  });
  const found = S.mods.found, updates = (found && found.mods) || [], unfit = (found && found.unfit) || [], running = S.mods.running || [];
  const newest = (f) => !S.mods.files.some((x) => x.id === f.id && x.md5 !== f.md5 && x.version > f.version);
  const check = act(async () => { try { await api('update', {action: 'check', kind: 'mods'}); } finally { await loadMods(); await loadUpdate(); drawView(); } });
  const updateAll = act(async () => {
    const can = S.game.connected && S.mods.sameVersion && updates.some((u) => running.some((k) => k.startsWith(u.id)));
    const r = await ask({title: t('mod_update_all_ask', updates.length), ok: t('mod_update_all'), help: t('mod_update_help', size(updates.reduce((n, u) => n + u.size, 0))), fields: h('div', {class: 'stack', style: {gap: '12px'}}, h('ul', {class: 'plain-list'}, updates.map((u) => h('li', {}, `${u.name} – ${t('mod_version', u.version)}`))), can ? h('label', {class: 'mod-pick'}, h('input', {type: 'checkbox', name: 'run'}), h('span', {}, h('b', {}, t('mod_use_run')), ' ', h('span', {class: 'tag warn'}, t('mod_experimental')), h('span', {class: 'soft hint block'}, t('mod_use_run_help')))) : null)});
    if (!r) return;
    await api('mods', {action: 'download', ids: updates.map((u) => u.content), use: {new: true, run: !!r.run, replace: true}});
    await loadMods(); drawView();
  });
  const line = (f, where, on, used, toggle, edit, off) => {
    const input = h('input', {type: 'checkbox', checked: on, disabled: off, 'aria-label': `${f.name}: ${t('mod_use_' + where)}`, 'data-focus': where + modKey(f), onchange: async (e) => { const want = e.target.checked; e.target.disabled = true; try { await toggle(want); } catch (err) { report(err); } if (S.view === 'mods') drawView(); }});
    return h('div', {class: 'mod-use'}, h('span', {class: 'switch'}, input, h('span', {})), h('span', {class: 'grow'}, t('mod_use_' + where)), canSet(f) && on ? h('button', {class: 'btn small icon', type: 'button', title: t('mod_settings'), 'aria-label': `${f.name}: ${t('mod_use_' + where)}, ${t('mod_settings')}`, disabled: off, onclick: act(edit)}, icon('settings')) : null);
  };
  const remove = (f, used) => act(async () => {
    if (!await ask({title: t('mod_delete_ask', f.name), help: t('mod_delete_help') + (used ? ' ' + t('mod_delete_new') : ''), ok: t('delete'), bad: true})) return;
    await api('mods', {action: 'delete', key: modKey(f), off: true}); await loadMods(); if (S.modCat && !S.modCat.error) await findMods(0).catch(() => {}); drawView();
  });
  const card = (f) => {
    const x = modInfo(f), next = S.mods.next.find((m) => modKey(m) === modKey(f)), run = running.includes(modKey(f)), u = newest(f) && updates.find((y) => y.id === f.id), wrong = next && (S.modWrong || {})[modKey(f)];
    return h('li', {class: 'mod-row mod-have'}, h('button', {type: 'button', class: 'mod-open', onclick: () => modDetail(x), 'aria-label': `${f.name} – ${t('mod_about')}`}, modPicture(x)),
      h('div', {class: 'grow'}, h('div', {class: 'row'}, h('b', {}, f.name), h('span', {class: 'soft'}, t('mod_version', f.version))),
        h('div', {class: 'row'}, run ? h('span', {class: 'tag good'}, t('mod_runs')) : null, f.official === false ? h('span', {class: 'tag warn', title: t('mod_foreign_help')}, t('mod_foreign')) : null, newest(f) ? null : h('span', {class: 'tag'}, t('mod_older')), unfit.includes(f.id) ? h('span', {class: 'tag bad', title: t('mod_unfit_help', found.for)}, t('mod_unfit', found.for)) : null, f.bad ? h('span', {class: 'tag bad'}, t('mod_bad')) : null),
        h('div', {class: 'soft hint'}, `${f.id} · ${size(f.size)}`), wrong ? wrong.map((p) => h('div', {class: 'bad-text'}, p)) : null),
      h('div', {class: 'mod-uses'}, f.bad ? null : [
        line(f, 'new', !!next, next, (on) => switchNew(f, on), () => editMod(next, (p) => act(() => saveNext(S.mods.next.map((m) => (modKey(m) === modKey(f) ? {...m, params: p} : m))))()), S.mods.busy || !!S.modDraft.new),
        line(f, 'run', run, null, (on) => switchRunning(f, on), () => switchRunning(f, true, true), S.mods.busy || !S.game.connected || !S.mods.sameVersion)], u ? button(t('mod_update_to', u.version), installMod({...u, state: 'update'}), 'small go', {disabled: S.mods.busy}) : null),
      h('div', {class: 'mod-last'},
        f.removable ? h('button', {class: 'btn small icon', type: 'button', title: run ? t('mod_runs_stop') : t('delete'), 'aria-label': `${t('delete')}: ${f.name}`, disabled: S.mods.busy || run, onclick: remove(f, !!next)}, icon('trash')) : null));
  };
  return [modLoadBar(), h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_files')), updates.length ? button(t('mod_update_all'), updateAll, 'go', {disabled: S.mods.busy}) : null, S.mods.files.length ? button(t('upd_check'), check, '', {disabled: S.mods.busy, 'data-focus': 'mods-check'}) : null, button(t('mod_upload'), send, '', {disabled: S.mods.busy})),
    h('div', {class: 'pad stack', style: {gap: '6px'}}, h('div', {class: 'soft'}, t('mod_files_help')), !S.mods.files.length ? null : found ? h('div', {class: 'soft hint'}, found.error ? h('span', {class: 'bad-text'}, errorText(found)) : updates.length ? h('b', {}, t('mod_updates_n', updates.length)) : t('mod_updates_none'), ' ', t(found.auto ? 'upd_checked_auto' : 'upd_checked', when(found.time)), ' · ', t('mod_plan'), ' ', h('a', {href: '#updates'}, t('updates'))) : h('div', {class: 'soft hint'}, t('mod_never_checked')),
      S.mods.version && !S.mods.sameVersion ? h('div', {class: 'note'}, t('e_mods_version') + ' ' + S.mods.clientVersion) : null),
    S.mods.files.length ? h('ul', {class: 'mod-list'}, S.mods.files.map(card)) : h('div', {class: 'empty stack', style: {gap: '14px'}}, h('div', {}, t('mod_no_files')), h('div', {}, button(t('mod_open_catalogue'), act(() => openModTab('catalogue')), 'go'))))];
}
PAGES.mods = () => {
  const head = header(t('mods'));
  watchPictures();
  if (!S.mods) return [head, h('div', {class: 'soft'}, t('loading'))];
  const tabs = MOD_TABS.filter((x) => !isMapKind(S.addKind) || !['new', 'run'].includes(x));
  return [head, kindSwitch(), h('div', {class: 'tabs-row'}, segment(S.modTab, tabs.map((x) => [x, t('mod_tab_' + x)]), (v) => act(() => openModTab(v))())),
    h('div', {class: 'stack'}, S.modTab !== 'run' && modsWorking() ? modProgress(S.mods.job) : null, (isAddon() ? {new: newAddonsPage, run: runAddonsPage, files: addonFilesPage, catalogue: cataloguePage} : {new: newModsPage, run: runModsPage, files: filesPage, catalogue: cataloguePage})[S.modTab]())];
};
EVENTS.mods = () => {
  if (S.view !== 'mods') return;
  const was = S.mods && S.mods.busy;
  loadMods().then(async () => {
    if (was && !S.mods.busy && S.modCat && !S.modCat.error) await findMods(0).catch(() => {});
    if (S.view === 'mods') refreshView();
  }).catch(() => {});
};
EVENTS.modpicture = (d) => {
  if (!d || S.view !== 'mods') return;
  for (const x of [...(S.mods ? S.mods.files : []), ...(S.addons ? S.addons.files : []), ...((S.modCat && S.modCat.items) || [])]) if (modKey(x) === d.key) x.picture = d.state;
  document.querySelectorAll(`[data-mod="${CSS.escape(d.key)}"]`).forEach((e) => e.replaceWith(modPicture(e.modInfo, e.modLarge)));
};
