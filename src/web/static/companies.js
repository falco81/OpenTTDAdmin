'use strict';
/* Companies: figures, passwords, access, editing and vehicles. */

const COLOUR_NAMES = [['Dark blue', 'Tmavě modrá'], ['Pale green', 'Světle zelená'], ['Pink', 'Růžová'], ['Yellow', 'Žlutá'], ['Red', 'Červená'], ['Light blue', 'Světle modrá'], ['Green', 'Zelená'], ['Dark green', 'Tmavě zelená'], ['Blue', 'Modrá'], ['Cream', 'Krémová'], ['Mauve', 'Fialková'], ['Purple', 'Fialová'], ['Orange', 'Oranžová'], ['Brown', 'Hnědá'], ['Grey', 'Šedá'], ['White', 'Bílá']];
const VEHICLE_KINDS = ['trains', 'road_vehicles', 'ships', 'aircraft'];
const VEHICLE_STATES = ['v_running', 'v_stopped', 'v_insidedepot', 'v_at_station', 'v_broken', 'v_crashed'];

/** Explains how to turn editing on, or nothing when it already works. */
function editingNote() {
  if (!S.game.connected || S.game.script) return null;
  return h('div', {class: 'note row', style: {marginBottom: '18px'}}, h('div', {class: 'grow', style: {flexBasis: '320px'}}, h('b', {}, t('editing_off_title')), h('div', {}, t('editing_off_help'))),
    button(t(S.busyEditing ? 'working' : 'editing_on'), turnEditingOn, 'go', {disabled: !!S.busyEditing, 'data-focus': 'editing'}));
}
async function turnEditingOn() {
  if (!await ask({title: t('editing_ask'), help: t('editing_ask_help'), ok: t('editing_on')})) return;
  S.busyEditing = true; drawView();
  try { await api('company/editing', {}); toast(t('editing_done')); } catch (e) { report(e); } finally { S.busyEditing = false; drawView(); loadView().catch(() => {}); }
}
const needEditing = () => { if (S.game.script) return true; toast(t('e_editing_off'), true); return false; };

async function loadCompany() {
  if (!S.pick || !S.game.connected) return;
  const id = S.pick, d = await api('company?id=' + id);
  if (S.pick === id) S.company = d;
}
async function loadVehicles() {
  if (!S.game.script || !S.pick) return;
  const id = S.pick, d = await api('vehicles?company=' + id);
  if (S.pick === id) S.vehicles = {company: id, rows: d};
}
async function loadCompanies() {
  if (!S.pick || !companyById(S.pick)) { const c = [...S.companies].sort((a, b) => b.value - a.value)[0]; S.pick = c ? c.id : null; }
  await Promise.all([loadCompany(), S.companyTab === 'vehicles' ? loadVehicles() : api('history?hours=' + S.hours).then((d) => { S.history = d; })]);
}
function pickCompany(id) {
  if (S.view !== 'companies') { S.pick = id; go('companies'); return; }
  if (S.pick !== id) { S.pick = id; S.company = null; S.vehicles = null; }
  drawView(); loadView().catch(report);
}

/* ---- operations ---- */
async function editCompany(c) {
  if (!needEditing()) return;
  const d = (await api('company?id=' + c.id)).detail;
  if (!d) { toast(t('e_script_silent'), true); return; }
  const field = (name, label, value, props, help) => h('label', {class: 'field'}, t(label), h('input', {name, value: String(value), ...props}), help ? h('span', {class: 'soft hint'}, help) : null);
  const colour = (name, label, value) => h('fieldset', {class: 'field swatches'}, h('legend', {}, t(label)), h('div', {}, LIVERY.map((x, i) => { const n = COLOUR_NAMES[i][LANG === 'cs' ? 1 : 0]; return h('label', {title: n}, h('input', {type: 'radio', name, value: String(i), checked: i === value, 'aria-label': n}), h('i', {style: {background: x}})); })));
  const cash = {type: 'number', required: true, step: '1'};
  const r = await ask({title: t('edit_company', c.name), ok: t('save'), wide: true, fields: h('div', {class: 'form2'},
    field('name', 'company_name', c.name, {required: true, maxlength: '31'}), field('manager', 'manager', c.manager, {required: true, maxlength: '31'}),
    field('balance', 'money', d.balance, {...cash, min: '-1000000000000000', max: '1000000000000000'}, t('pounds_hint')),
    field('loan', 'loan', d.loan, {...cash, min: '0', max: '2000000000', step: '10000'}, t('loan_hint')),
    field('max_loan', 'max_loan', d.max_loan, {...cash, min: '0', max: '2000000000'}, t('max_loan_hint')),
    h('label', {class: 'field'}, t('renew'), h('select', {name: 'renew'}, h('option', {value: '', selected: !d.renew}, t('off')), h('option', {value: '1', selected: d.renew}, t('on')))),
    field('renew_months', 'renew_months', d.renew_months, {type: 'number', min: '-12', max: '12', required: true}, t('renew_months_hint')),
    field('renew_money', 'renew_money', d.renew_money, {type: 'number', min: '0', max: '2000000', required: true}),
    colour('colour1', 'colour1', d.colour1), colour('colour2', 'colour2', d.colour2))});
  if (!r) return;
  const change = {}, put = (k, v, old) => { if (v !== old) change[k] = v; };
  put('name', r.name.trim(), c.name); put('manager', r.manager.trim(), c.manager); put('renew', !!r.renew, d.renew);
  for (const k of ['balance', 'loan', 'max_loan', 'renew_months', 'renew_money', 'colour1', 'colour2']) put(k, +r[k], d[k]);
  if (!Object.keys(change).length) return;
  try { await api('company', {id: c.id, change}); toast(t('company_changed')); } finally { await loadView().catch(() => {}); }
}
async function changeMoney(c) {
  if (!needEditing()) return;
  const r = await ask({title: t('money_title', c.name), help: t('money_help', money(c.money)), ok: t('save'), fields: [
    h('label', {class: 'field'}, t('what_to_do'), h('select', {name: 'how'}, ['add', 'take', 'set'].map((k) => h('option', {value: k}, t('money_' + k))))),
    h('label', {class: 'field'}, t('amount'), h('input', {name: 'amount', type: 'number', min: '0', max: '1000000000000000', step: '1', required: true}), h('span', {class: 'soft hint'}, t('pounds_hint')))]});
  if (!r) return;
  const d = (await api('company?id=' + c.id)).detail;
  if (!d) throw new ApiError(t('e_script_silent'));
  const n = +r.amount;
  await api('company', {id: c.id, change: {balance: r.how === 'set' ? n : d.balance + (r.how === 'add' ? n : -n)}});
  toast(t('money_changed')); await loadView();
}
async function companyPassword(c) {
  const r = await ask({title: t('password_title', c.name), help: t('password_help', c.id), ok: t('save'), check: samePasswords, fields: [
    passwordField('password', 'new_password', {maxlength: '32', pattern: '\\S{4,32}', required: true, placeholder: t('company_password_rule')}), passwordField('repeat', 'repeat_password', {maxlength: '32', required: true}),
    h('label', {class: 'row'}, h('input', {type: 'checkbox', name: 'lock'}), t('password_lock'))]});
  if (!r) return;
  await api('company/password', {company: c.id, password: r.password, repeat: r.repeat, lock: !!r.lock});
  toast(t('company_password_saved')); await loadView();
}
async function removeCompanyPassword(c) {
  if (!await ask({title: t('password_remove_ask', c.name), help: t('password_remove_help'), ok: t('remove'), bad: true})) return;
  await api('company/password', {company: c.id, password: '', repeat: ''}); toast(t('password_removed')); await loadView();
}
async function openCompany(c, open) {
  try {
    if (!await ask({title: t(open ? 'open_ask' : 'lock_ask', c.name), help: t(open ? 'open_help' : 'lock_help'), ok: t(open ? 'open_do' : 'lock_do')})) return;
    await api('company/open', {company: c.id, open}); toast(t(open ? 'open_done' : 'lock_done'));
  } finally { await loadView().catch(() => {}); drawView(); }
}
async function removeAccess(c) {
  if (!await ask({title: t('remove_access_ask', c.name), help: t('remove_access_help'), ok: t('remove_access'), bad: true})) return;
  const r = await api('action', {action: 'disallow_all', company: c.id}); toast(t('access_removed', r.removed)); await loadView();
}
async function deleteCompany(c) {
  if (!await ask({title: t('delete_company_ask', c.name), help: t('delete_company_help'), ok: t('delete_company'), bad: true})) return;
  await api('action', {action: 'reset_company', company: c.id}); toast(t('company_deleted'));
}
async function writeToCompany(c) { S.chatTo = 'company:' + c.id; go('chat'); }
async function fleet(c, action) {
  if (!needEditing()) return;
  if (!await ask({title: t('fleet_' + action + '_ask', c.name), help: t(action === 'sell' ? 'fleet_sell_help' : 'fleet_help'), ok: t('fleet_' + action), bad: action === 'sell'})) return;
  await api('vehicles', {company: c.id, all: true, action}); toast(t('fleet_started'));
  setTimeout(() => { if (S.view === 'companies') loadView().catch(() => {}); }, 4000);
}
async function gotoHeadquarters(c) {
  const d = (await api('company?id=' + c.id)).detail;
  if (!d) throw new ApiError(t('e_editing_off'));
  if (d.hq_x < 0) throw new ApiError(t('no_hq'));
  showOnMap(d.hq_x, d.hq_y);
}
const companyItems = (c) => [c.name,
  [t('open'), () => pickCompany(c.id)], [t('play_as'), () => playAs(c.id)], [t('show_hq'), () => gotoHeadquarters(c)], null,
  [t('edit'), () => editCompany(c)], [t('change_money'), () => changeMoney(c)], [t('set_password'), () => companyPassword(c)], [t('remove_access'), () => removeAccess(c)],
  S.clients.some((x) => x.company === c.id) ? [t('write'), () => writeToCompany(c)] : false, null,
  ...['start', 'stop', 'depot', 'sell'].map((a) => [t('fleet_' + a), () => fleet(c, a), a === 'sell' ? 'bad' : '']), null,
  [t('delete_company'), () => deleteCompany(c), 'bad']];

/* ---- vehicles ---- */
async function vehicleAction(v, action, name) {
  await api('vehicles', {company: S.vehicles.company, vehicle: v.i, action, name});
  toast(t('vehicle_done')); await new Promise((r) => setTimeout(r, 300)); await loadVehicles(); drawView();
}
const vehicleItems = (v) => [v.n,
  [t('show_on_map'), () => showOnMap(v.x, v.y)], null,
  [t('rename'), async () => { const r = await ask({title: t('rename_title', v.n), ok: t('save'), fields: h('label', {class: 'field'}, t('name'), h('input', {name: 'name', value: v.n, maxlength: '31', required: true}))}); if (r) await vehicleAction(v, 'name', r.name); }],
  v.s === 1 || v.s === 2 ? [t('v_start'), () => vehicleAction(v, 'start')] : [t('v_stop'), () => vehicleAction(v, 'stop')],
  v.s === 2 ? false : [t('v_depot'), () => vehicleAction(v, 'depot')], null,
  [t('v_sell'), async () => { if (await ask({title: t('v_sell_ask', v.n), help: t('v_sell_help'), ok: t('v_sell'), bad: true})) await vehicleAction(v, 'sell'); }, 'bad', v.s !== 2]];
function vehicleTable() {
  if (!S.game.script) return h('div', {class: 'empty'}, t('e_editing_off'));
  if (!S.vehicles || S.vehicles.company !== S.pick) return h('div', {class: 'empty'}, t('working'));
  return dataTable('vehicles', S.vehicles.rows, [['n', 'name', 'text', (v) => v.n], ['t', 'kind', 'text', (v) => t(VEHICLE_KINDS[v.t])], ['s', 'state', 'text', (v) => t(VEHICLE_STATES[v.s] || 'v_running')],
    ['p', 'profit_this_year', 'num', (v) => v.p, money], ['q', 'profit_last_year', 'num', (v) => v.q, money], ['v', 'value_now', 'num', (v) => v.v, money], ['r', 'reliability', 'num', (v) => v.r, (x) => x + ' %'], ['a', 'age', 'num', (v) => v.a, (x) => t('years', num(Math.floor(x / 365)))]], vehicleItems, 'no_vehicles');
}

/* ---- page ---- */
const COLS = [['name', 'company', (c) => c.name], ['money', 'money', (c) => c.money], ['value', 'value', (c) => c.value], ['income', 'income', (c) => c.income], ['vehicles', 'vehicles', (c) => total(c.vehicles)]];
/** Marks a company that is open to everyone and the players who are in it now. */
function companyTags(c) {
  const inside = S.clients.filter((x) => x.company === c.id).map((x) => x.name);
  if (!c.open && !inside.length && !c.powers.length) return null;
  return h('span', {class: 'name-tags'}, c.powers.length && S.game.powers ? h('span', {class: 'tag power', title: t('pow_name') + ': ' + c.powers.map((k) => t('pow_' + k)).join(', ')}, t('pow_tag')) : null, c.open ? h('span', {class: 'tag temporary', title: t('open_on')}, t('tag_open')) : null,
    inside.length ? h('span', {class: 'tag members', title: t('players_online') + ': ' + inside.join(', ')}, inside.length === 1 ? inside[0] : t('tag_members', inside.length)) : null);
}
function companyTable() {
  if (!S.companies.length) return h('div', {class: 'empty'}, t('no_companies'));
  const [key, dir] = S.sort, get = COLS.find((c) => c[0] === key)[2], here = S.view === 'companies';
  const list = [...S.companies].sort((a, b) => { const x = get(a), y = get(b); return (typeof x === 'string' ? x.localeCompare(y, locale()) : x - y) * dir; });
  return h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, COLS.map(([k, label]) => h('th', {class: k === 'name' ? null : 'num', 'aria-sort': k === key ? (dir > 0 ? 'ascending' : 'descending') : null}, h('button', {type: 'button', 'data-on': k === key ? '1' : null, 'data-focus': 'sort-' + k, onclick: () => { S.sort = [k, k === key ? -dir : k === 'name' ? 1 : -1]; drawView(); }}, t(label)))), h('th', {}, h('span', {class: 'sr'}, t('action'))))),
    h('tbody', {}, list.map((c) => h('tr', {'data-pick': '1', class: here && S.pick === c.id ? 'on' : null, onclick: () => pickCompany(c.id), oncontextmenu: contextMenu(() => companyItems(c))},
      h('td', {}, h('div', {class: 'co'}, livery(c), h('button', {type: 'button', class: 'plain', 'data-focus': 'co-' + c.id, 'aria-pressed': String(here && S.pick === c.id)}, c.name), companyTags(c))),
      h('td', {class: 'num'}, money(c.money)), h('td', {class: 'num'}, money(c.value)), h('td', {class: 'num'}, money(c.income)), h('td', {class: 'num'}, num(total(c.vehicles))), h('td', {class: 'num'}, more(() => companyItems(c), 'cm-' + c.id)))))));
}
PAGES.companies = () => {
  const c = companyById(S.pick), d = S.company && S.company.id === S.pick ? S.company : null;
  const members = c ? S.clients.filter((x) => x.company === c.id) : [];
  const kinds = ['trains', 'trucks', 'buses', 'aircraft', 'ships'], x = d && d.detail;
  const facts = !c ? [] : [['company_number', c.id], ['manager', c.manager], ['founded', c.founded], ['money', money(c.money)], ['loan', money(c.loan)], x && ['max_loan', money(x.max_loan)], ['rating', num(c.rating)], ...kinds.map((k, i) => [k, num(c.vehicles[i])]), ['stations', num(total(c.stations))], ['players_online', members.length ? members.map((m) => m.name).join(', ') : '0']].filter(Boolean);
  return [header(t('companies')), offlineNote(), editingNote(), h('div', {class: 'split'},
    h('div', {class: 'stack'}, h('section', {class: 'sheet'}, companyTable()), c ? companyDetails(c) : null),
    c ? h('div', {class: 'stack'},
      h('section', {class: 'sheet'}, h('div', {class: 'title', oncontextmenu: contextMenu(() => companyItems(c))}, livery(c), h('h2', {class: 'grow'}, c.name), more(() => companyItems(c), 'cmore')), h('div', {class: 'pad stack'},
        h('dl', {class: 'facts'}, facts.map(([k, v]) => [h('dt', {}, t(k)), h('dd', {}, String(v))])),
        h('div', {class: 'row'}, button(t('edit'), act(() => editCompany(c)), 'go', {'data-focus': 'cedit'}), button(t('change_money'), act(() => changeMoney(c)), '', {'data-focus': 'cmoney'}), button(t('play_as'), act(() => playAs(c.id)), '', {'data-focus': 'cplay'}), button(t('delete_company'), act(() => deleteCompany(c)), 'bad', {'data-focus': 'cdel'})))),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('company_access'))), !d ? h('div', {class: 'empty'}, t('working')) : [
        h('div', {class: 'pad stack', style: {gap: '10px'}},
          h('label', {class: 'row', style: {flexWrap: 'nowrap'}}, h('span', {class: 'grow'}, h('b', {}, t('open_label')), h('div', {class: 'soft hint'}, t(d.open ? 'open_on' : 'open_off'))), h('span', {class: 'switch', style: {flex: 'none'}}, h('input', {type: 'checkbox', checked: d.open, 'data-focus': 'copen', onchange: (e) => act(() => openCompany(c, e.target.checked))()}), h('span')))),
        h('div', {class: 'pad stack', style: {gap: '10px', borderTop: '1px solid var(--line)'}},
          h('div', {class: 'row'}, h('span', {class: 'soft'}, t('password')), d.password ? secretText('company-' + c.id, () => d.password.password) : h('span', {class: 'grow'}, t('password_none')), button(t(d.password ? 'change' : 'set'), act(() => companyPassword(c)), 'small', {'data-focus': 'cpw'}), d.password ? button(t('remove'), act(() => removeCompanyPassword(c)), 'small bad', {'data-focus': 'cpwd'}) : null),
          h('p', {class: 'soft hint'}, d.password ? t('password_how', c.id) : t('password_why'))),
        h('div', {class: 'sub'}, t('allowed_players')),
        d.keys.length ? h('div', {class: 'keys'}, d.keys.map((k) => accessRow(c, d, k))) : h('div', {class: 'empty'}, t('nobody_allowed')),
        h('div', {class: 'pad row'}, button(t('add_key'), act(async () => { const r = await ask({title: t('add_key_title', c.name), help: t('add_key_help'), ok: t('allow'), fields: h('label', {class: 'field'}, t('player_key'), h('input', {name: 'key', pattern: '[0-9A-Fa-f]{64}', required: true, autocomplete: 'off', spellcheck: 'false'}))}); if (r) { await api('access', {key: r.key, add: [c.id]}); toast(t('allowed')); await loadView(); } }), 'small', {'data-focus': 'addkey'}), d.keys.length ? button(t('remove_access'), act(() => removeAccess(c)), 'small bad', {'data-focus': 'noaccess'}) : null)])) : null)];
};
/** One player with access. Permanent access stays, temporary access ends when the company is locked. */
function accessRow(c, d, k) {
  const name = k.name || t('unknown_player'), id = 'c' + k.key.slice(0, 12), kind = k.temporary ? 'key_temporary' : 'key_permanent';
  const stuck = k.temporary && d.open && k.online;
  const drop = async () => {
    if (!await ask({title: t('drop_key_ask', name, c.name), help: t(d.open && k.online ? 'drop_key_open' : d.open ? 'drop_key_later' : 'drop_key_help'), ok: t('remove'), bad: true})) return;
    const r = await api('access', {key: k.key, remove: [c.id]});
    toast(t(r.temporary.length ? 'access_now_temporary' : 'access_one_removed')); await loadView();
  };
  const keep = async () => { await api('access', {key: k.key, add: [c.id]}); toast(t('access_kept')); await loadView(); };
  return h('div', {class: 'key-row' + (k.temporary ? ' temporary' : ''), oncontextmenu: contextMenu(() => [name, [t('copy_key'), () => copyText(k.key)], k.temporary ? [t('keep_access'), keep] : false, [t('remove_one_access'), drop, 'bad', stuck]])},
    h('div', {class: 'grow'}, h('div', {class: 'row'}, h('b', {}, name), h('span', {class: 'tag ' + (k.temporary ? 'temporary' : 'permanent'), title: t(kind + '_help')}, t(kind)), k.online ? h('span', {class: 'tag'}, t('online')) : null),
      keyText(k.key, id), k.seen ? h('div', {class: 'soft hint'}, t('last_seen', when(k.seen))) : null),
    h('div', {class: 'row'}, k.temporary ? button(t('keep_access'), act(keep), 'small', {'data-focus': 'keep' + id}) : null, button(t('remove'), act(drop), 'small bad', {'data-focus': 'k' + id, disabled: stuck, title: stuck ? t('drop_key_stuck') : null})));
}
function companyDetails(c) {
  const tab = segment(S.companyTab, [['development', t('development')], ['vehicles', t('vehicles')]], (v) => { S.companyTab = v; drawView(); loadView().catch(report); });
  if (S.companyTab === 'vehicles') return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('div', {class: 'grow'}, tab), S.game.script ? more(() => [t('vehicles'), [t('refresh'), () => loadView()], null, ...['start', 'stop', 'depot', 'sell'].map((a) => [t('fleet_' + a), () => fleet(c, a), a === 'sell' ? 'bad' : ''])], 'fleet') : null), vehicleTable());
  const pts = S.history.filter((p) => p.c === c.id).map((p) => [p.t * 1000, p[S.metric]]);
  const setHours = (v) => { S.hours = v; loadView().catch(report); };
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('div', {class: 'grow'}, tab),
    segment(S.metric, [['value', t('value')], ['money', t('money')], ['vehicles', t('vehicles')]], (v) => { S.metric = v; drawView(); }),
    segment(S.hours, [[24, t('hours_24')], [168, t('days_7')], [2160, t('days_90')]], setHours)),
  pts.length > 1 ? lineChart(pts, S.metric === 'vehicles' ? num : money) : h('div', {class: 'empty'}, t('no_history')));
}
