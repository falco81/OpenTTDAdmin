'use strict';
/* ---- updates of OpenTTDAdmin and upgrades of the OpenTTD server ---- */
const UPDATE_STEPS = {
  app: [['start', 'upd_start'], ['download', 'upd_download'], ['verify', 'upd_verify'], ['install', 'upd_install_step'], ['restart', 'upd_restart']],
  game: [['start', 'upd_start'], ['download', 'upd_download'], ['verify', 'gup_verify'], ['backup', 'gup_backup'], ['install', 'gup_install'], ['restart', 'gup_restart']]
};
const INSTALL_STEPS = [['start', 'upd_start'], ['download', 'upd_download'], ['verify', 'gup_verify'], ['install', 'gin_files'], ['restart', 'gin_start']];
const firstTime = (kind, j) => kind === 'game' && !j.from; // the first installation has no version before it
const PRODUCT = {app: 'OpenTTDAdmin', game: 'gup_server'};
const productOf = (kind) => (kind === 'game' ? S.update.game : kind === 'mods' || kind === 'pictures' ? S.update[kind] : S.update);
const modUpdatesFound = () => { const f = S.update && S.update.mods.found; return f ? (f.mods || []).concat(f.addons || []) : []; };
const updateRunning = (kind) => !!(S.update && productOf(kind).job && UPDATE_STEPS[kind].some(([s]) => s === productOf(kind).job.state));
const foundIn = (p) => (p.found && (p.found.releases || p.found.games)) || [];
const updatesFound = () => (S.update ? foundIn(S.update).length + foundIn(S.update.game).length : 0);
let updateTimer = null;
async function loadUpdate() {
  S.update = await api('update');
  if (S.drafts.updateUrl === undefined) S.drafts.updateUrl = S.update.url;
  refreshTop(); watchUpdate();
}
/** Follows a running update. The web service restarts during its own one, so missing answers are expected. */
function watchUpdate() {
  clearTimeout(updateTimer);
  if (!updateRunning('app') && !updateRunning('game')) return;
  updateTimer = setTimeout(async () => {
    const state = () => ['app', 'game'].map((k) => (productOf(k).job || {}).state).join(), before = state();
    try { S.update = await api('update'); } catch (e) { if (S.update.job && S.update.job.state === 'install') S.update.job.state = 'restart'; }
    if (!S.me) return;
    if (S.update.version !== S.me.version) { location.reload(); return; }
    if (state() !== before) {
      if (!updateRunning('game')) loadBackups().catch(() => {}); // an upgrade makes a backup too
      refreshTop(); if (S.view === 'updates') drawView();
    }
    watchUpdate();
  }, 1500);
}
async function saveUpdateUrl(url) {
  await api('update', {action: 'url', url});
  delete S.drafts.updateUrl;
  toast(t('upd_url_saved')); await loadView();
}
/** What the catalogue says about the used mods and another version of OpenTTD. */
async function modsForUpgrade(version) {
  let list;
  try { list = await api('mods/compat?version=' + encodeURIComponent(version)); } catch (e) { return h('div', {class: 'note'}, h('b', {}, t('gup_mods_unknown')), h('div', {}, e.message)); }
  if (!list.length) return null;
  const odd = list.filter((m) => m.state !== 'ok');
  if (!odd.length) return h('div', {class: 'note good'}, t('gup_mods_ok', version));
  return h('div', {class: 'note' + (odd.some((m) => m.state === 'gone' && m.run) ? ' bad' : '')}, h('b', {}, t('gup_mods')), h('ul', {class: 'plain-list'}, odd.map((m) => h('li', {}, `${m.name || m.id} – ${t('gup_mod_' + m.state, version)}`))), h('div', {}, t('gup_mods_help')));
}
async function installUpdate(kind, version) {
  const game = kind === 'game', g = S.update.game;
  const mods = game ? await modsForUpgrade(version) : null;
  const help = game ? h('div', {class: 'stack', style: {gap: '10px'}}, h('span', {}, t('gup_ask_help')), mods, h('b', {}, t('gup_players', version)), version === g.client ? null : h('b', {}, t('gup_client', g.client))) : t('upd_ask_help');
  if (!await ask({title: t(game ? 'gup_ask' : 'upd_ask', version), help, ok: t('upd_install', version)})) return;
  await api('update', {action: 'install', kind, version});
  await loadView();
}
/** The stages of a running update: finished ones are ticked, the current one turns. */
function updateSteps(kind, j) {
  const first = firstTime(kind, j), steps = first ? INSTALL_STEPS : UPDATE_STEPS[kind], at = steps.findIndex(([s]) => s === j.state);
  return h('div', {class: 'pad progress'},
    h('div', {class: 'row', role: 'status'}, h('b', {class: 'grow'}, t(first ? 'gin_running' : 'upd_running', j.version)), h('span', {class: 'soft'}, t('upd_step', at + 1, steps.length, t(steps[at][1])))),
    h('ol', {class: 'steps', style: {gridTemplateColumns: `repeat(${steps.length}, minmax(0, 1fr))`}}, steps.map(([, label], i) => h('li', {class: i < at ? 'done' : i === at ? 'now' : null, 'aria-current': i === at ? 'step' : null}, h('span', {class: 'dot', 'aria-hidden': 'true'}, i < at ? icon('check') : String(i + 1)), h('span', {}, t(label))))),
    h('div', {class: 'soft hint'}, t(first ? 'gin_wait' : kind === 'game' ? 'gup_wait' : 'upd_wait')));
}
function updateJob(kind, j) {
  if (!j) return null;
  if (updateRunning(kind)) return updateSteps(kind, j);
  if (j.state === 'done') return h('div', {class: 'pad soft'}, `${t('upd_done', j.version)} · ${when(j.time)}`);
  const log = ['update_install', 'gup_start', 'gup_broken', 'gin_start'].includes(j.error), tail = h('pre', {class: 'log-tail', tabindex: '0'}, j.detail);
  setTimeout(() => { tail.scrollTop = tail.scrollHeight; });
  return h('div', {class: 'pad'}, h('div', {class: 'note bad'}, h('b', {}, `${t(firstTime(kind, j) ? 'gin_failed' : 'upd_failed', j.version)} · ${when(j.time)}`), h('div', {}, errorText({error: j.error, detail: log ? '' : j.detail})), log && j.detail ? tail : null));
}
/** Asks for the few things that matter for the first map, everything else can be changed later. */
async function installGame() {
  const v = S.update.game.client, field = (label, node) => h('label', {class: 'field'}, label, node);
  const size = (name) => h('select', {name}, [6, 7, 8, 9, 10, 11, 12].map((n) => h('option', {value: n, selected: n === 9}, num(2 ** n))));
  const fields = S.update.game.configured ? h('div', {class: 'note'}, t('gin_kept')) : h('div', {class: 'stack', style: {gap: '12px'}},
    field(t('gin_name'), h('input', {name: 'name', required: true, maxlength: '60', value: 'OpenTTD server', autocomplete: 'off'})),
    field(t('gin_password'), h('input', {name: 'password', maxlength: '32', autocomplete: 'off', spellcheck: 'false'})),
    h('div', {class: 'pair'}, field(t('gin_public'), h('select', {name: 'public'}, h('option', {value: ''}, t('gin_hidden')), h('option', {value: '1'}, t('gin_listed')))), field(t('gin_clients'), h('input', {name: 'clients', type: 'number', min: '2', max: '255', required: true, value: '25'}))),
    h('div', {class: 'pair'}, field(t('gin_width'), size('mapX')), field(t('gin_height'), size('mapY'))),
    h('div', {class: 'pair'}, field(t('gin_climate'), h('select', {name: 'climate'}, ['temperate', 'arctic', 'tropic', 'toyland'].map((c) => h('option', {value: c}, t('gin_' + c))))), field(t('gin_year'), h('input', {name: 'year', type: 'number', min: '1', max: '5000', required: true, value: '1950'}))));
  const r = await ask({title: t('gin_ask', v), help: t('gin_help'), ok: t('gin_install', v), fields, check: (d) => (d.name !== undefined && (new TextEncoder().encode(d.name.trim()).length > 79 || new TextEncoder().encode(d.password).length > 32) ? t('gin_long') : '')});
  if (!r) return;
  const setup = S.update.game.configured ? undefined : {name: r.name.trim(), password: r.password.trim(), public: !!r.public, clients: +r.clients, mapX: +r.mapX, mapY: +r.mapY, climate: r.climate, year: +r.year};
  await api('update', {action: 'install', kind: 'game', version: v, setup});
  await loadView();
}
function missingGame() {
  const g = S.update.game, running = updateRunning('game'), busy = running || updateRunning('app');
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t(PRODUCT.game)), running ? null : button(t('gin_install', g.client), act(installGame), 'go', {disabled: busy, 'data-focus': 'install-new'})),
    updateJob('game', g.job), running ? null : h('div', {class: 'pad stack', style: {gap: '6px'}}, h('b', {}, t('gin_none')), h('div', {class: 'soft'}, t('gin_about'))));
}
/** One product: its installed version, the last check, a running update and the versions on offer. */
function product(kind) {
  const p = productOf(kind), game = kind === 'game', busy = updateRunning('app') || updateRunning('game'), f = p.found, list = foundIn(p), odd = game && !!p.version && !p.stable;
  const check = act(async () => { try { await api('update', {action: 'check', kind}); } finally { await loadUpdate(); drawView(); } });
  const state = f && f.error ? h('div', {class: 'note bad'}, errorText(f)) : list.length || odd ? null : h('div', {}, t(f ? 'upd_none' : 'upd_unknown'));
  return h('section', {class: 'sheet'},
    h('div', {class: 'title'}, h('h2', {class: 'grow'}, game ? t(PRODUCT.game) : PRODUCT.app), h('span', {class: 'soft'}, t('upd_installed')), h('b', {}, p.version || '–'), button(t('upd_check'), check, list.length ? '' : 'go', {disabled: busy || odd, 'data-focus': 'check-' + kind})),
    updateJob(kind, p.job),
    odd ? h('div', {class: 'pad'}, h('div', {class: 'note'}, t('gup_odd', p.version))) : null,
    updateRunning(kind) ? null : h('div', {class: 'pad stack', style: {gap: '6px'}}, state, f ? h('div', {class: 'soft hint'}, t(f.auto ? 'upd_checked_auto' : 'upd_checked', when(f.time))) : null),
    updateRunning(kind) ? null : list.map((r, i) => h('div', {class: 'pad stack', style: {gap: '10px', borderTop: '1px solid var(--line)'}},
      h('div', {class: 'row'}, h('b', {}, r.version), h('span', {class: 'soft grow'}, `${new Date(r.date).toLocaleDateString(locale(), {dateStyle: 'medium'})} · ${bytes(r.size)}`), button(t('upd_install', r.version), act(() => installUpdate(kind, r.version)), i ? '' : 'go', {disabled: busy || (game && !S.game.connected), 'data-focus': `install-${kind}-${i}`})),
      game && r.version !== p.client ? h('div', {class: 'note'}, t('gup_client', p.client)) : null,
      game && !S.game.connected ? h('div', {class: 'soft'}, errorText({error: 'gup_offline'})) : null,
      r.notes ? h('div', {class: 'notes', lang: 'en', tabindex: '0'}, r.notes) : null)),
    game ? h('div', {class: 'pad soft hint', style: {borderTop: '1px solid var(--line)'}}, t('gup_about', p.backups)) : null);
}
/** When to look for new versions. Every change is saved at once. */
function planRow(kind) {
  const plan = {...productOf(kind).plan}, label = kind === 'game' ? t(PRODUCT.game) : kind === 'mods' ? t('mods') : kind === 'pictures' ? t('pic_plan') : PRODUCT.app;
  const save = (change) => act(async () => { Object.assign(plan, change); await api('update', {action: 'plan', kind, plan: {every: plan.every, day: plan.day, time: plan.time}}); await loadUpdate(); drawView(); }, 'saved')();
  const pick = (name, value, options, set) => h('select', {'aria-label': `${label}: ${name}`, 'data-focus': `plan-${kind}-${name}`, onchange: (e) => save(set(e.target.value))}, options.map(([v, text]) => h('option', {value: v, selected: String(v) === String(value)}, text)));
  const weekday = (d) => new Date(Date.UTC(2023, 0, 1 + d)).toLocaleDateString(locale(), {weekday: 'long', timeZone: 'UTC'});
  return h('div', {class: 'row plan'}, h('b', {}, label),
    pick(t('plan_every'), plan.every, [['off', t('plan_off')], ['day', t('plan_day')], ['week', t('plan_week')]], (v) => ({every: v})),
    plan.every === 'week' ? pick(t('plan_weekday'), plan.day, [1, 2, 3, 4, 5, 6, 0].map((d) => [d, weekday(d)]), (v) => ({day: +v})) : null,
    plan.every === 'off' ? null : h('input', {type: 'time', required: true, value: plan.time, 'aria-label': `${label}: ${t('time')}`, 'data-focus': `plan-${kind}-time`, onchange: (e) => { if (e.target.value) save({time: e.target.value.slice(0, 5)}); }}));
}
PAGES.updates = () => {
  const u = S.update;
  if (!u) return [header(t('updates')), h('div', {class: 'empty'}, t('working'))];
  const busy = updateRunning('app') || updateRunning('game');
  const form = h('form', {class: 'pad stack', style: {gap: '12px'}, onsubmit: act(() => saveUpdateUrl(S.drafts.updateUrl))},
    h('label', {class: 'field'}, t('upd_url'), draft('updateUrl', {type: 'url', required: true, pattern: 'https://.+', maxlength: '500', spellcheck: 'false', autocomplete: 'off', 'data-focus': 'updateUrl'})),
    h('div', {class: 'soft'}, t('upd_url_help')),
    h('div', {class: 'row'}, h('button', {class: 'btn go', disabled: busy}, t('save')), u.url === u.default ? null : button(t('upd_default'), act(() => saveUpdateUrl(u.default)), '', {disabled: busy})));
  return [header(t('updates')),
    h('div', {class: 'stack'}, product('app'), S.update.game.missing || updateRunning('game') && firstTime('game', S.update.game.job) ? missingGame() : product('game'),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('plan_title'))), h('div', {class: 'pad stack', style: {gap: '12px'}}, h('div', {class: 'soft'}, t('plan_help')), planRow('app'), planRow('game'), planRow('mods'), h('div', {class: 'soft hint'}, t('plan_zone', u.now, u.zone)))),
      picturesPanel(),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('upd_source'))), form))];
};
