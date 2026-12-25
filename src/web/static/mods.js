'use strict';
/* ---- mods (NewGRF) of the server ---- */
const MOD_TABS = ['new', 'run', 'files', 'catalogue'];
const MOD_STEPS = ['save', 'change', 'test', 'load', 'watch'];
const modKey = (m) => m.id + '|' + m.md5;
const modFile = (m) => S.mods.files.find((f) => modKey(f) === modKey(m));
const modName = (m) => m.name || (modFile(m) || {}).name || m.id;
const modsWorking = () => !!(S.mods && S.mods.job && !['done', 'failed'].includes(S.mods.job.state));
const sameMods = (a, b) => JSON.stringify(a.map((m) => [modKey(m), m.params])) === JSON.stringify(b.map((m) => [modKey(m), m.params]));

async function loadMods() {
  S.mods = await api('mods');
  S.modTab = S.modTab || 'new';
  S.modDraft = S.modDraft || {};
  const loads = S.game.connected && !S.mods.busy ? S.game.loads : null;
  if (S.modTab === 'run' && loads !== null && (!S.modRun || S.modRun.loads !== loads)) {
    try { S.modRun = {...await api('mods/running'), loads}; S.modRunError = null; } catch (e) { S.modRun = null; S.modRunError = e.message; }
    delete S.modDraft.run;
  }
}
async function findMods(from, again) {
  const q = S.drafts.modSearch || '';
  const r = await api(`mods/catalogue?q=${encodeURIComponent(q)}&from=${from}${again ? '&again=1' : ''}`);
  if (q !== (S.drafts.modSearch || '')) return;
  S.modCat = from ? {...r, items: S.modCat.items.concat(r.items)} : r;
}
async function openModTab(tab) {
  S.modTab = tab; drawView();
  if (tab === 'run') await loadMods();
  if (tab === 'catalogue' && !S.modCat) { try { await findMods(0); } catch (e) { S.modCat = {error: e.message, items: []}; } }
  if (S.view === 'mods' && S.modTab === tab) drawView();
}

/* ---- settings of one mod ---- */
const paramGet = (list, s) => (s.nr < list.length ? Math.floor(list[s.nr] / 2 ** s.bit) % 2 ** s.bits : s.def);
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
function newModsPage() {
  const l = modList('new', S.mods.next);
  return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_new')), l.add), h('div', {class: 'pad soft'}, t('mod_new_help')), l.body,
    h('div', {class: 'pad row'}, button(t('save'), act(async () => {
      const r = await api('mods', {action: 'next', mods: l.list}), wrong = (r.result || []).filter((m) => m.bad || (m.errors || []).length);
      delete S.modDraft.new; await loadMods();
      S.mods.next.forEach((m) => { const x = wrong.find((y) => modKey(y) === modKey(m)); if (x) m.errors = x.errors.length ? x.errors : [t('mod_off')]; });
      drawView(); toast(t(wrong.length ? 'mod_saved_wrong' : 'mod_saved'));
    }), 'go', {disabled: !l.changed || S.mods.busy}), l.changed ? button(t('mod_revert'), l.drop) : null, l.changed ? h('span', {class: 'soft'}, t('mod_unsaved')) : null))];
}
function modProgress(j) {
  const at = MOD_STEPS.indexOf(j.state);
  return h('section', {class: 'sheet'}, h('div', {class: 'pad progress'}, h('div', {class: 'row', role: 'status'}, h('b', {class: 'grow'}, t(j.state === 'back' ? 'mod_back' : 'mod_changing')), at < 0 ? null : h('span', {class: 'soft'}, t('upd_step', at + 1, MOD_STEPS.length, t('mod_step_' + j.state)))),
    at < 0 ? h('div', {class: 'busy-bar'}, h('i', {style: {width: '60%'}})) : h('ol', {class: 'steps', style: {gridTemplateColumns: `repeat(${MOD_STEPS.length}, minmax(0, 1fr))`}}, MOD_STEPS.map((s, i) => h('li', {class: i < at ? 'done' : i === at ? 'now' : null, 'aria-current': i === at ? 'step' : null}, h('span', {class: 'dot', 'aria-hidden': 'true'}, i < at ? icon('check') : String(i + 1)), h('span', {}, t('mod_step_' + s))))),
    h('div', {class: 'soft hint'}, t('mod_wait'))));
}
function runModsPage() {
  if (modsWorking()) return [modProgress(S.mods.job)];
  const j = S.mods.job, last = !j ? null : j.state === 'done' ? h('div', {class: 'note good'}, `${t('mod_done')} · ${when(j.time)}`) : h('div', {class: 'note bad'}, h('b', {}, `${t('mod_failed')} · ${when(j.time)}`), h('div', {}, errorText(j)), h('div', {}, t(j.back ? 'mod_went_back' : j.error === 'mods_back' ? 'mod_not_back' : 'mod_untouched')));
  if (!S.game.connected) return [last, offlineNote()];
  if (!S.modRun) return [last, h('section', {class: 'sheet'}, h('div', {class: 'empty'}, S.modRunError || t('loading')))];
  const l = modList('run', S.modRun.mods, S.modRun.uses);
  const change = act(async () => {
    const gone = S.modRun.mods.filter((m) => !l.list.some((x) => modKey(x) === modKey(m)) && (S.modRun.uses || {})[m.id]);
    const foreign = l.list.filter((m) => (modFile(m) || {}).official === false);
    const what = (u) => Object.entries(u).map(([k, n]) => `${t('mod_use_' + k)}: ${num(n)}`).join(', ');
    const help = h('div', {class: 'stack', style: {gap: '10px'}}, h('span', {}, t('mod_change_help')), gone.length ? h('div', {class: 'note bad'}, h('b', {}, t('mod_lose')), gone.map((m) => h('div', {}, `${modName(m)} – ${what(S.modRun.uses[m.id])}`))) : null, foreign.length ? h('div', {class: 'note'}, t('mod_foreign_ask', foreign.map(modName).join(', '))) : null);
    if (!await ask({title: t('mod_change_ask'), help, ok: t('mod_change'), bad: true})) return;
    await api('mods', {action: 'change', mods: l.list});
    delete S.modDraft.run; S.modRun = null; await loadMods(); drawView();
  });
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
const getMod = (content) => act(async () => { await api('mods', {action: 'download', ids: [content]}); await loadMods(); if (!S.mods.busy && S.modCat) await findMods(0); drawView(); });
function filesPage() {
  const send = () => pick('.grf,.tar,.zip', async (f) => {
    const r = await api('mods/file?name=' + encodeURIComponent(f.name), undefined, {method: 'PUT', body: f});
    toast(t('mod_uploaded', r.added)); await loadMods(); drawView();
  });
  const remove = (f) => act(async () => { if (!await ask({title: t('mod_delete_ask', f.name), help: t('mod_delete_help'), ok: t('delete'), bad: true})) return; await api('mods', {action: 'delete', key: modKey(f)}); await loadMods(); drawView(); });
  return [modLoadBar(), h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('mod_tab_files')), button(t('mod_upload'), send, '', {disabled: S.mods.busy})), h('div', {class: 'pad soft'}, t('mod_files_help')),
    S.mods.files.length ? h('ul', {class: 'mod-list'}, S.mods.files.map((f) => h('li', {class: 'mod-row'}, h('div', {class: 'grow'},
      h('div', {class: 'row'}, h('b', {}, f.name), h('span', {class: 'soft'}, t('mod_version', f.version)), f.official ? h('span', {class: 'tag good'}, t('mod_official')) : f.official === false ? h('span', {class: 'tag warn', title: t('mod_foreign_help')}, t('mod_foreign')) : null, f.bad ? h('span', {class: 'tag bad'}, t('mod_bad')) : null),
      h('div', {class: 'soft hint'}, `${f.id} · ${f.file} · ${size(f.size)}`), f.text ? h('details', {}, h('summary', {}, t('mod_about')), h('div', {class: 'mod-text'}, f.text), modLink(f.url)) : null),
      h('div', {class: 'row'}, f.update ? button(t('mod_get_new', f.newer), getMod(f.update), 'small', {disabled: S.mods.busy}) : null, f.removable ? button(t('delete'), remove(f), 'small', {disabled: S.mods.busy}) : null)))) : h('div', {class: 'empty'}, t('mod_no_files')))];
}
const modLink = (url) => (/^https?:\/\//.test(url || '') ? h('a', {href: url, target: '_blank', rel: 'noopener noreferrer'}, url) : null);
function cataloguePage() {
  const c = S.modCat, input = draft('modSearch', {type: 'search', placeholder: t('mod_search'), 'aria-label': t('mod_search'), autocomplete: 'off', style: {width: '100%'}});
  const search = act(async () => { await findMods(0); drawView(); });
  const row = (x) => h('li', {class: 'mod-row'}, h('div', {class: 'grow'}, h('div', {class: 'row'}, h('b', {}, x.name), h('span', {class: 'soft'}, x.version), h('span', {class: 'soft'}, size(x.size)), x.state === 'have' ? h('span', {class: 'tag good'}, t('mod_have')) : x.state === 'update' ? h('span', {class: 'tag warn'}, t('mod_newer')) : null),
    x.text ? h('details', {}, h('summary', {}, x.text.split('\n')[0].slice(0, 140)), h('div', {class: 'mod-text'}, x.text), modLink(x.url)) : modLink(x.url)),
  x.state === 'have' ? null : button(t(x.state === 'update' ? 'mod_update' : 'mod_install'), getMod(x.content), 'small', {disabled: S.mods.busy}));
  return [modLoadBar(), h('section', {class: 'sheet'}, h('form', {class: 'pad row', onsubmit: search}, h('div', {class: 'grow'}, input), h('button', {class: 'btn go'}, t('mod_find'))),
    !c ? h('div', {class: 'empty'}, t('loading')) : c.error ? h('div', {class: 'pad stack', style: {gap: '12px'}}, h('div', {class: 'note bad'}, c.error), h('div', {}, button(t('mod_again'), act(async () => { S.modCat = null; await openModTab('catalogue'); })))) : [
      h('div', {class: 'pad soft'}, t('mod_found', num(c.total), num(c.all))),
      c.items.length ? h('ul', {class: 'mod-list'}, c.items.map(row)) : h('div', {class: 'empty'}, t('mod_not_found')),
      c.items.length < c.total ? h('div', {class: 'pad'}, button(t('mod_more'), act(async () => { await findMods(c.items.length); drawView(); }))) : null])];
}
PAGES.mods = () => {
  const head = header(t('mods'));
  if (!S.mods) return [head, h('div', {class: 'soft'}, t('loading'))];
  return [head, h('div', {class: 'tabs-row'}, segment(S.modTab, MOD_TABS.map((x) => [x, t('mod_tab_' + x)]), (v) => act(() => openModTab(v))())),
    h('div', {class: 'stack'}, S.modTab !== 'run' && modsWorking() ? modProgress(S.mods.job) : null, {new: newModsPage, run: runModsPage, files: filesPage, catalogue: cataloguePage}[S.modTab]())];
};
EVENTS.mods = () => {
  if (S.view !== 'mods') return;
  const was = S.mods && S.mods.busy;
  loadMods().then(async () => {
    if (was && !S.mods.busy && S.modCat && !S.modCat.error) await findMods(0).catch(() => {});
    if (S.view === 'mods') refreshView();
  }).catch(() => {});
};
