'use strict';
/* Players: everybody who has ever been on the server, with visits, addresses and what they wrote. */
Object.assign(S, {people: null, person: null, personData: null, personPicked: false, personShow: 'all', peopleTab: 'people', peopleFind: '', peopleWho: 'all', log: {q: '', range: 'week', from: '', to: '', who: '', groups: [], lines: null, more: false, open: null}});
const NO_KEY = '-', PEOPLE_AT_ONCE = 100;
const SPOKEN = ['chat', 'team', 'private', 'admin_private', 'admin_company'], TROUBLE = ['kicked', 'rule_kick', 'rule_warned', 'rule_ban'], TOLD = ['answer', 'notice'];
const TALK = [...SPOKEN, 'admin', 'server', 'command', ...TOLD], LOG_GROUPS = ['talk', 'commands', 'server', 'events', 'trouble'], LOG_RANGES = {hour: 1, day: 24, week: 168, month: 720, all: 0};
const BAD_ENDS = ['kicked', 'cheat', 'commands'];

const clientOf = (key) => (key && key !== NO_KEY ? S.clients.filter((c) => c.key === key) : []);
const personOf = (key) => S.people && S.people.players.find((p) => p.key === key);
const personName = (p) => (p.key === NO_KEY ? t('pl_unknown') : p.name || t('pl_unnamed'));
const roleDef = (id) => S.people && S.people.roles.find((r) => r.id === id);
const roleName = (r) => r.name || t('role_' + r.id), roleAbout = (r) => (r.name ? [r.about, r.free ? t('role_free_on') : '', r.commands ? t('role_commands_on') : ''].filter(Boolean).join(' ') || t('role_own_plain') : t('role_' + r.id + '_help'));
const roleTag = (id) => { const r = roleDef(id); return r ? h('span', {class: 'tag role ' + (r.name ? 'own' : r.id)}, icon(id === 'admin' ? 'admins' : id === 'moderator' ? 'chat' : 'check'), roleName(r)) : null; };
/** The powers of a role or a player. */
const powerChips = (list) => (list.length ? list.map((k) => h('span', {class: 'tag power', title: t('pow_' + k + '_help')}, t('pow_' + k))) : h('span', {class: 'soft'}, t('pow_none')));
const warningsOf = (p) => p.warnings.filter((w) => !w.until || new Date(w.until) > new Date());
const warnTag = (p) => { const l = warningsOf(p), w = l.sort((a, b) => b.count / b.of - a.count / a.of)[0]; return w ? h('span', {class: 'tag bad', title: l.map((x) => `${t('grn_' + x.rule)}: ${x.count} / ${x.of}`).join(', ')}, `! ${w.count} / ${w.of}`) : null; };
const banOf = (p) => (p.key === NO_KEY ? null : S.people.bans.find((b) => b.key === p.key));
const banUntil = (b) => (b.until ? t('pl_banned_until', when(b.until)) : t('pl_banned_ever'));
const unbanKey = (key) => act(async () => { await postPeople({action: 'unban', key}, 'unbanned'); });
function ago(d) {
  const s = (Date.now() - new Date(d)) / 1000, f = new Intl.RelativeTimeFormat(locale(), {numeric: 'auto', style: 'short'});
  return s < 3600 ? f.format(-Math.max(1, Math.round(s / 60)), 'minute') : s < 86400 ? f.format(-Math.round(s / 3600), 'hour') : s < 30 * 86400 ? f.format(-Math.round(s / 86400), 'day') : new Date(d).toLocaleDateString(locale(), {dateStyle: 'medium'});
}
function face(p, big) {
  const on = clientOf(p.key).length > 0;
  return h('span', {class: 'face' + (big ? ' big' : '') + (on ? ' on' : ''), 'aria-hidden': 'true'}, p.key === NO_KEY ? '?' : [...(p.name || '?')][0].toUpperCase());
}

/* ---- countries of addresses ---- */
const COUNTRIES = new Map(); // address: code, null when it is not known
async function loadCountries(ips) {
  const ask = [...new Set(ips)].filter((ip) => ip && !COUNTRIES.has(ip));
  for (let i = 0; i < ask.length; i += 1000) {
    const part = ask.slice(i, i + 1000), found = await api('countries', {ips: part});
    part.forEach((ip) => COUNTRIES.set(ip, found[ip] || null));
  }
}
function countryName(ip) {
  const c = COUNTRIES.get(ip);
  if (!c) return '';
  if (c === 'local') return t('pl_local');
  try { return new Intl.DisplayNames(locale(), {type: 'region'}).of(c); } catch (e) { return c; }
}
function flag(ip) {
  if (!ip) return null;
  const c = COUNTRIES.get(ip), name = countryName(ip);
  if (!c) return h('span', {class: 'flag none', title: t('geo_unknown')});
  if (c === 'local') return h('span', {class: 'flag home', title: name, role: 'img', 'aria-label': name}, icon('home'));
  return h('img', {class: 'flag', src: `flags/${c.toLowerCase()}.svg`, alt: name, title: name, width: '20', height: '15', decoding: 'sync', onerror: (e) => e.target.replaceWith(h('span', {class: 'flag none', title: name}))});
}

async function loadPlayers() {
  const [people, bans] = await Promise.all([api('players'), S.game.connected ? api('bans') : []]);
  await loadCountries(people.players.filter((p) => !p.web).flatMap((p) => p.ips).concat(bans.map((b) => b.address))).catch(() => {});
  S.people = people; S.bans = bans;
  if (S.person && !personOf(S.person)) { S.person = S.personData = null; S.personPicked = false; }
  if (!S.person) { const first = filteredPeople()[0]; S.person = first ? first.key : null; }
  if (S.person) await loadPerson();
  if (S.peopleTab === 'search' && S.log.lines && !S.log.grown && !S.log.open) { await loadLog(); showLog(); }
}
/** Loads the newest visits and keeps the older ones that are already on the page. */
async function loadPerson() {
  const key = S.person, d = await api('players/one?key=' + key), old = S.personData;
  if (S.person !== key) return;
  if (old && old.key === key && d.visits.length) {
    for (const v of d.visits) { // keep the older lines that were opened
      const was = old.visits.find((x) => x.id === v.id);
      if (was && was.grown && v.all.length) { v.all = was.all.filter((m) => m.id < v.all[0].id).concat(v.all); v.earlier = was.earlier; v.grown = true; }
    }
    const last = d.visits[d.visits.length - 1].id, rest = old.visits.filter((v) => v.id < last);
    if (rest.length) { d.visits.push(...rest); d.more = old.more; }
  }
  S.personData = d;
}
async function pickPerson(key) {
  if (S.person !== key) S.personData = null;
  Object.assign(S, {person: key, personPicked: true, peopleTab: 'people'});
  if (!personOf(key)) Object.assign(S, {peopleFind: '', peopleWho: 'all'});
  if (S.view !== 'players') { go('players'); return; }
  drawView();
  if (window.innerWidth <= 1050 || S.over) scroller().scrollTop = 0;
  await loadPerson(); if (S.view === 'players') refreshView();
}
let peopleTimer = 0;
function peopleChanged() {
  if (S.view !== 'players') return;
  clearTimeout(peopleTimer);
  peopleTimer = setTimeout(() => { if (S.view === 'players') loadPlayers().then(() => { if (S.view === 'players') refreshView(); }).catch(() => {}); }, 700);
}
EVENTS.history = peopleChanged;
async function postPeople(body, done) { await api('players', body); toast(t(done)); await loadPlayers(); drawView(); }

function filteredPeople() {
  const q = S.peopleFind.trim().toLowerCase();
  return S.people.players.filter((p) => (S.peopleWho === 'online' ? clientOf(p.key).length : S.peopleWho === 'role' ? p.role : S.peopleWho === 'note' ? p.note : S.peopleWho === 'warned' ? warningsOf(p).length : true)
    && (!q || p.names.some((n) => n.toLowerCase().includes(q)) || p.ips.some((i) => i.toLowerCase().includes(q) || countryName(i).toLowerCase().includes(q)) || p.key.toLowerCase().startsWith(q) || p.note.toLowerCase().includes(q)))
    .sort((a, b) => (clientOf(b.key).length ? 1 : 0) - (clientOf(a.key).length ? 1 : 0) || new Date(b.last) - new Date(a.last));
}

/* ---- operations ---- */
async function setRole(p) {
  const now = p.role || 'none', none = {id: 'none', name: '', powers: []};
  const r = await ask({title: t('role_title', personName(p)), help: t('role_help'), ok: t('save'), wide: true, first: 'input:checked', fields: h('div', {class: 'choices cards'}, [none, ...S.people.roles].map((k) =>
    h('label', {class: 'choice'}, h('input', {type: 'radio', name: 'role', value: k.id, checked: k.id === now}), h('span', {}, h('b', {}, roleName(k)), h('span', {class: 'soft hint block'}, roleAbout(k)), k.powers.length ? h('span', {class: 'name-tags'}, powerChips(k.powers)) : null))))});
  if (!r || r.role === now) return;
  await api('players/role', {key: p.key, role: r.role === 'none' ? '' : r.role});
  toast(t('role_saved')); await loadPlayers(); drawView();
}
const powersOff = () => S.game.connected && !S.game.powers;
/** Powers need the newest game script in the running map. */
function powersNote() {
  if (!powersOff()) return null;
  return h('div', {class: 'note row'}, h('div', {class: 'grow', style: {flexBasis: '320px'}}, h('b', {}, t('pow_off_title')), h('div', {}, t('pow_off_help'))),
    button(t(S.busyEditing ? 'working' : S.game.script ? 'msg_reload' : 'editing_on'), turnEditingOn, 'go', {disabled: !!S.busyEditing, 'data-focus': 'editing'}));
}
async function editPowers(p) {
  const role = roleDef(p.role), by = (k) => !!role && role.powers.includes(k);
  const r = await ask({title: t('pow_title', personName(p)), help: t('pow_player_help'), ok: t('save'), wide: true, first: 'select', fields: h('div', {class: 'stack'}, h('div', {class: 'power-list'}, S.people.powers.map((k) => {
    const pick = h('select', {name: k}, h('option', {value: ''}, t(by(k) ? 'pow_by_role_on' : 'pow_by_role_off')), h('option', {value: 'on'}, t('pow_on')), h('option', {value: 'off'}, t('pow_off')));
    pick.value = k in p.powers ? (p.powers[k] ? 'on' : 'off') : '';
    return h('label', {class: 'power-row'}, h('span', {class: 'grow'}, h('b', {}, t('pow_' + k)), h('span', {class: 'soft hint block'}, t('pow_' + k + '_help'))), pick);
  })), h('p', {class: 'soft hint'}, t('pow_company')))});
  if (!r) return;
  await api('players/powers', {key: p.key, powers: Object.fromEntries(S.people.powers.filter((k) => r[k]).map((k) => [k, r[k] === 'on']))});
  toast(t(powersOff() ? 'pow_saved_off' : 'pow_saved')); await loadPlayers(); drawView();
}
async function editRole(d) {
  const own = !d || !!d.name, has = d ? d.powers : [];
  const row = (name, on, title, help) => h('label', {class: 'choice'}, h('input', {type: 'checkbox', name, checked: on}), h('span', {}, h('b', {}, title), h('span', {class: 'soft hint block'}, help)));
  const r = await ask({title: d ? t('role_edit', roleName(d)) : t('role_new'), help: own ? null : roleAbout(d), ok: t(d ? 'save' : 'role_create'), wide: true, fields: h('div', {class: 'stack'},
    own ? [h('label', {class: 'field'}, t('role_name'), h('input', {name: 'name', maxlength: '30', required: true, value: d ? d.name : '', autocomplete: 'off'})), h('label', {class: 'field'}, t('role_about'), h('input', {name: 'about', maxlength: '200', value: d ? d.about : '', autocomplete: 'off'})),
      h('div', {}, h('h3', {}, t('role_rights')), h('div', {class: 'choices cards'}, row('free', !!d && d.free, t('role_free'), t('role_free_help')), row('commands', !!d && d.commands, t('role_commands'), t('role_commands_help'))))] : null,
    h('div', {}, h('h3', {}, t('pow_name')), h('p', {class: 'soft hint'}, t('pow_role_help')), h('div', {class: 'choices cards'}, S.people.powers.map((k) => row('p_' + k, has.includes(k), t('pow_' + k), t('pow_' + k + '_help')))), h('p', {class: 'soft hint'}, t('pow_company'))))});
  if (!r) return;
  await api('roles', {action: 'save', id: d ? d.id : '', name: r.name || '', about: r.about || '', free: !!r.free, commands: !!r.commands, powers: S.people.powers.filter((k) => r['p_' + k])});
  toast(t('role_def_saved')); await loadPlayers(); drawView();
}
async function deleteRole(d) {
  const n = S.people.players.filter((p) => p.role === d.id).length;
  if (!await ask({title: t('role_delete', d.name), help: t('role_delete_help', num(n)), ok: t('delete'), bad: true})) return;
  await api('roles', {action: 'delete', id: d.id}); toast(t('role_deleted')); await loadPlayers(); drawView();
}
const pardon = (p, rule) => act(() => postPeople({action: 'pardon', key: p.key, rule: rule || ''}, 'pl_pardoned'));
const pardonAll = act(async () => { if (await ask({title: t('pl_pardon_all'), help: t('pl_pardon_all_help'), ok: t('pl_pardon')})) await postPeople({action: 'pardon_all'}, 'pl_pardoned'); });
async function editNote(p) {
  const r = await ask({title: t('pl_note_title', personName(p)), help: t('pl_note_help'), ok: t('save'), fields: h('label', {class: 'field'}, t('pl_note'), h('textarea', {name: 'note', rows: '5', maxlength: '1000'}, p.note))});
  if (r) await postPeople({action: 'note', key: p.key, note: r.note}, 'pl_saved');
}
async function banAddress(ip, name) {
  const r = await ask({title: t('ban_title', name ? `${name} (${ip})` : ip), help: t('ban_help', ip), ok: t('ban'), bad: true, fields: reasonField()});
  if (!r) return;
  await api('action', {action: 'ban_address', value: ip, text: r.text}); toast(t('banned')); await loadPlayers(); drawView();
}
async function deletePerson(p) {
  const r = await ask({title: t('pl_delete_title', personName(p)), help: t('pl_delete_help') + (p.role ? ' ' + t('pl_delete_role') : ''), ok: t('pl_delete'), bad: true});
  if (!r) return;
  Object.assign(S, {person: null, personData: null, personPicked: false});
  await postPeople({action: 'player', key: p.key}, 'pl_deleted');
}
async function deleteVisit(v) { if (await ask({title: t('pl_delete_visit'), help: t('pl_delete_visit_help', when(v.start)), ok: t('delete'), bad: true})) { S.personData.visits = S.personData.visits.filter((x) => x.id !== v.id); await postPeople({action: 'visit', id: v.id}, 'pl_deleted'); } }
async function deleteLine(m) {
  if (!await ask({title: t('pl_delete_line'), help: m.text, ok: t('delete'), bad: true})) return;
  if (S.personData) S.personData.visits.forEach((v) => { v.lines = v.lines.filter((x) => x.id !== m.id); });
  if (S.log.lines) S.log.lines = S.log.lines.filter((x) => x.id !== m.id);
  if (S.log.open) S.log.open.lines = S.log.open.lines.filter((x) => x.id !== m.id);
  S.chat = S.chat.filter((x) => x.id !== m.id);
  await postPeople({action: 'line', id: m.id}, 'pl_deleted');
}
const personFile = (p) => { location.href = '/api/players/file?key=' + p.key; };
function personItems(p) {
  const c = clientOf(p.key)[0], known = p.key !== NO_KEY;
  return [personName(p), ...(c ? playerItems(c).slice(1, 5).filter((x) => x && x[0] !== t('copy_key')).concat([null]) : []),
    known ? [t('role_set'), () => setRole(p)] : false, known ? [t('pow_name'), () => editPowers(p)] : false, warningsOf(p).length ? [t('pl_pardon_menu'), pardon(p)] : false, known ? [t('pl_note_edit'), () => editNote(p)] : false, known ? [t('copy_key'), () => copyText(p.key)] : false, p.ip && !p.web ? [t('copy_address'), () => copyText(p.ip)] : false, [t('pl_export'), () => personFile(p)], null,
    c ? [t('kick'), () => players.kick(c), 'bad'] : false, p.ip && !p.web ? [t('ban'), () => banAddress(p.ip, personName(p)), 'bad'] : false, [t('pl_delete'), () => deletePerson(p), 'bad']];
}

/* ---- list ---- */
function peopleList() {
  const all = S.people.players, list = filteredPeople(), limit = S.shown.people || PEOPLE_AT_ONCE;
  const find = h('input', {type: 'search', id: 'people-find', placeholder: t('pl_find'), 'aria-label': t('pl_find'), value: S.peopleFind, autocomplete: 'off', oninput: (e) => { S.peopleFind = e.target.value; const p = e.target.selectionStart; drawView(); $('people-find').focus(); $('people-find').setSelectionRange(p, p); }});
  const count = {all: all.length, online: all.filter((p) => clientOf(p.key).length).length, role: all.filter((p) => p.role).length, note: all.filter((p) => p.note).length, warned: all.filter((p) => warningsOf(p).length).length};
  const row = (p) => {
    const c = clientOf(p.key)[0];
    return h('li', {}, h('button', {type: 'button', class: 'person', 'aria-pressed': String(p.key === S.person), 'data-focus': 'person-' + p.key, onclick: act(() => pickPerson(p.key)), oncontextmenu: contextMenu(() => personItems(p))}, face(p),
      h('span', {class: 'who'}, h('span', {class: 'line'}, h('b', {}, personName(p)), banOf(p) ? h('span', {class: 'tag bad'}, t('pl_banned')) : warnTag(p)), h('span', {class: 'soft hint'}, c ? companyName(c.company) : t('last_seen', ago(p.last)), p.lines ? ' · ' + t('pl_lines_n', num(p.lines)) : '')),
      h('span', {class: 'side'}, roleTag(p.role), h('span', {class: 'soft hint ip'}, p.web || c && c.web ? [icon('live'), h('span', {}, t('web_client'))] : [flag(p.ip), h('span', {title: p.ip}, p.ip)]))));
  };
  return h('section', {class: 'sheet people'}, h('div', {class: 'people-top'}, find,
    h('div', {class: 'chips'}, ['all', 'online', 'warned', 'role', 'note'].map((k) => h('button', {type: 'button', class: 'chip', 'aria-pressed': String(S.peopleWho === k), 'data-focus': 'who-' + k, onclick: () => { S.peopleWho = k; drawView(); }}, t('pl_who_' + k), h('span', {class: 'soft'}, num(count[k]))))), S.peopleWho === 'warned' && count.warned ? button(t('pl_pardon_all'), pardonAll, 'small', {'data-focus': 'pardon-all'}) : null),
  list.length ? h('ul', {class: 'people-list', id: 'people-list'}, list.slice(0, limit).map(row), list.length > limit ? h('li', {class: 'empty'}, button(t('show_all', num(list.length)), () => { S.shown.people = 1e9; drawView(); }, 'small')) : null) : h('div', {class: 'empty'}, t(all.length ? 'pl_none_found' : 'pl_none')));
}

/* ---- one player ---- */
// One line of the record: time, who, what. The same everywhere.
function logGroup(m) { return m.kind === 'command' ? 'command' : TOLD.includes(m.kind) || m.kind === 'server' ? 'server' : TROUBLE.includes(m.kind) ? 'trouble' : m.kind.startsWith('admin') ? 'staff' : SPOKEN.includes(m.kind) ? 'talk' : 'event'; }
function logLine(m, o = {}) {
  const g = logGroup(m), told = TOLD.includes(m.kind), tag = {private: 'pl_to_server', admin_private: 'c_private', team: 'c_team', admin_company: 'c_team'}[m.kind];
  const who = told || !m.author ? t('pl_server') : m.author, known = !told && m.key && personOf(m.key);
  const text = ['command', 'server', 'talk', 'staff'].includes(g) ? m.text : eventText(m);
  const plain = `${when(m.time)} ${told ? toldTo(m) : who}: ${text}`;
  return h('div', {class: `tl g-${g}` + (o.own && m.key === o.own ? ' own' : '') + (o.target ? ' target' : '') + (o.open ? ' can-open' : ''), oncontextmenu: contextMenu(() => [clock(m.time), known ? [t('pl_card'), () => pickPerson(m.key)] : false, [t('copy_message'), () => copyText(plain)], [t('delete'), () => deleteLine(m), 'bad']]), onclick: o.open ? (e) => { if (!e.target.closest('button') && !String(getSelection())) o.open(); } : undefined},
    h('time', {datetime: m.time, title: new Date(m.time).toLocaleString(locale())}, new Date(m.time).toLocaleTimeString(locale(), {hour: '2-digit', minute: '2-digit', second: '2-digit'})),
    h('span', {class: 'tl-who'}, known && !(o.own && m.key === o.own) ? h('button', {type: 'button', class: 'link', title: t('pl_card'), onclick: act(() => pickPerson(m.key))}, who) : who),
    h('span', {class: 'tl-text'}, told ? [h('span', {class: 'tag'}, '→ ' + (m.author || (m.company ? companyName(m.company) : t('everyone')))), ' '] : tag ? [h('span', {class: 'tag'}, t(tag)), ' '] : null, o.mark ? marked(text, o.mark) : text),
    o.open ? h('button', {class: 'icon tl-x', type: 'button', title: t('pl_around'), 'aria-label': t('pl_around'), 'aria-expanded': String(!!o.opened), 'data-focus': 'open-' + m.id, onclick: o.open}, icon('eye')) : h('button', {class: 'icon tl-x', type: 'button', title: t('delete'), 'aria-label': t('delete'), 'data-focus': 'line-' + m.id, onclick: act(() => deleteLine(m))}, icon('close')));
}
function marked(text, q) {
  const flat = (x) => Array.from(x, (c) => c.normalize('NFD')[0].toLowerCase()[0]).join(''), chars = Array.from(text), i = Array.from(flat(text)).join('').indexOf(flat(q));
  return i < 0 ? text : [chars.slice(0, i).join(''), h('mark', {}, chars.slice(i, i + Array.from(q).length).join('')), chars.slice(i + Array.from(q).length).join('')];
}
function visitOf(v, p) {
  const show = S.personShow, live = !v.end, seconds = ((live ? Date.now() : new Date(v.end)) - new Date(v.start)) / 1000;
  const mine = (m) => m.key === p.key, staff = (m) => m.kind === 'command' && !/^!(help|join|password)/.test(m.text);
  const lines = show === 'visits' ? [] : show === 'trouble' ? v.lines.filter((m) => TROUBLE.includes(m.kind) || staff(m)).map((m) => ({...m, key: p.key})) : v.all.filter((m) => !(mine(m) && ['join', 'leave'].includes(m.kind)) && (show === 'all' || TALK.includes(m.kind)));
  const end = !live && v.reason && !['gone'].includes(v.reason) ? h('span', {class: 'tag ' + (BAD_ENDS.includes(v.reason) ? 'bad' : 'warn')}, t('end_' + v.reason)) : null;
  if (show === 'chat' && !lines.some(mine) || show === 'trouble' && !lines.length && !BAD_ENDS.includes(v.reason)) return null;
  return h('article', {class: 'visit' + (live ? ' live' : '')}, h('header', {},
    h('b', {}, `${clock(v.start)} – ${live ? t('pl_now') : clock(v.end)}`), h('span', {class: 'soft'}, seconds < 60 ? t('pl_moment') : duration(seconds)), h('span', {class: 'soft addr ip'}, v.web ? t('web_client') : [flag(v.ip), h('span', {}, v.ip)]), v.name !== p.name ? h('span', {class: 'tag'}, v.name) : null, end, h('span', {class: 'grow'}),
    more(() => [when(v.start), v.web ? false : [t('copy_address'), () => copyText(v.ip)], [t('pl_delete_visit'), () => deleteVisit(v), 'bad']], 'visit-' + v.id)),
  v.earlier && ['all', 'chat'].includes(show) ? h('div', {}, button(t('older'), act(async () => { const x = await api(`players/record?visit=${v.id}&before=${v.all[0].id}`); v.all = x.lines.concat(v.all); v.earlier = x.more; v.grown = true; drawView(); }), 'small', {'data-focus': 'earlier-' + v.id})) : null,
  lines.length ? h('div', {class: 'tls'}, lines.map((m) => logLine(m, {own: p.key}))) : null);
}
function timeline(p, d) {
  const days = [];
  for (const v of d.visits) {
    const card = visitOf(v, p); if (!card) continue;
    const day = new Date(v.start).toLocaleDateString(locale(), {weekday: 'long', day: 'numeric', month: 'long', year: 'numeric'});
    if (!days.length || days[days.length - 1][0] !== day) days.push([day, []]);
    days[days.length - 1][1].push(card);
  }
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('pl_history')), segment(S.personShow, ['all', 'chat', 'visits', 'trouble'].map((k) => [k, t('pl_show_' + k)]), (v) => { S.personShow = v; drawView(); })),
    days.length ? h('div', {class: 'timeline'}, days.map(([day, cards]) => [h('h3', {}, day), cards])) : h('div', {class: 'empty'}, t(d.visits.length ? 'pl_nothing_here' : 'pl_no_visits')),
    d.more ? h('div', {class: 'empty'}, button(t('older'), act(async () => { const x = await api(`players/one?key=${p.key}&before=${d.visits[d.visits.length - 1].id}`); d.visits.push(...x.visits); d.more = x.more; drawView(); }), 'small', {'data-focus': 'visits-older'})) : null);
}
function addresses(p, d) {
  if (!d.addresses.length) return h('div', {class: 'empty'}, t(p.web ? 'pl_only_web' : 'pl_no_address'));
  return d.addresses.map((a) => h('div', {class: 'pl-addr'}, h('div', {class: 'pl-ip'}, flag(a.ip), h('code', {}, a.ip), h('span', {}, a.local ? h('span', {class: 'tag'}, t('pl_local')) : countryName(a.ip)), copyButton(() => a.ip, 'ip-' + a.ip, 'copy_address'), more(() => [a.ip, a.local ? false : [t('pl_whois'), () => window.open('https://stat.ripe.net/resource/' + encodeURIComponent(a.ip), '_blank', 'noopener')], [t('ban'), () => banAddress(a.ip), 'bad']], 'ipm-' + a.ip)),
    a.host ? h('div', {class: 'soft hint host'}, a.host) : null, h('div', {class: 'soft hint'}, t('pl_address_visits', num(a.visits), ago(a.last))),
    a.others.length ? h('div', {class: 'row hint'}, h('span', {class: 'soft'}, t('pl_same_address')), a.others.map((o) => h('button', {type: 'button', class: 'chip', onclick: act(() => pickPerson(o.key))}, o.key === NO_KEY ? t('pl_unknown') : o.name))) : null));
}
function personCard() {
  const p = personOf(S.person);
  if (!p) return h('section', {class: 'sheet'}, h('div', {class: 'empty'}, t('pl_pick')));
  const d = S.personData && S.personData.key === p.key ? S.personData : null, cs = clientOf(p.key), c = cs[0], known = p.key !== NO_KEY;
  const fact = (label, value) => h('div', {}, h('span', {class: 'soft hint'}, t(label)), h('b', {}, value));
  const tools = [
    c && button(t('write'), () => players.write(c), '', {'data-focus': 'pw'}), c && S.companies.length ? button(t('access'), act(async () => { await players.access(c); await loadPerson(); drawView(); }), '', {'data-focus': 'pa'}) : null, c && button(t('move'), act(() => players.move(c)), '', {'data-focus': 'pm'}),
    known ? button(t('role_set'), act(() => setRole(p)), '', {'data-focus': 'pr'}) : null, known ? button(t('pow_name'), act(() => editPowers(p)), '', {'data-focus': 'pp'}) : null, c && button(t('kick'), act(() => players.kick(c)), 'bad', {'data-focus': 'pk'}), p.ip && !p.web ? button(t('ban'), act(() => banAddress(p.ip, personName(p))), 'bad', {'data-focus': 'pb'}) : null, more(() => personItems(p), 'pmore')].filter(Boolean);
  const other = p.names.filter((n) => n !== p.name);
  return h('div', {class: 'stack'}, h('section', {class: 'sheet'}, h('div', {class: 'person-head'},
    h('button', {type: 'button', class: 'icon person-back', title: t('pl_back'), 'aria-label': t('pl_back'), onclick: () => { S.personPicked = false; drawView(); }}, icon('close')), face(p, true),
    h('div', {class: 'grow'}, h('div', {class: 'row'}, h('h2', {}, personName(p)), roleTag(p.role), c && c.web ? h('span', {class: 'tag'}, t('web_client')) : null), h('div', {class: 'soft'}, c ? [h('span', {class: 'tag members'}, t('pl_online')), ' ', companyName(c.company)] : t('last_seen', when(p.last)))),
    h('div', {class: 'row'}, tools)),
  h('div', {class: 'person-facts'}, fact('pl_first', p.visits ? when(p.first) : '–'), fact('pl_visits', num(p.visits)), fact('pl_time', p.visits ? duration(p.seconds) : '–'), fact('pl_lines', num(p.lines))),
  !known ? h('div', {class: 'pad soft'}, t('pl_unknown_help')) : h('dl', {class: 'person-id'}, h('dt', {}, t('player_key')), h('dd', {}, keyText(p.key, 'person')), other.length ? [h('dt', {}, t('pl_names')), h('dd', {class: 'row'}, other.map((n) => h('span', {class: 'tag'}, n)))] : null,
    d && d.access.length ? [h('dt', {}, t('pl_access')), h('dd', {class: 'row'}, d.access.map((a) => h('button', {type: 'button', class: 'chip', onclick: () => pickCompany(a.id)}, companyTag(a.id), a.temporary ? h('span', {class: 'tag temporary'}, t('key_temporary')) : null)))] : null,
    p.has.length || Object.keys(p.powers).length ? [h('dt', {}, t('pow_name')), h('dd', {class: 'row'}, powerChips(p.has), p.has.length && powersOff() ? h('span', {class: 'soft hint'}, t('pow_waits')) : null)] : null,
    banOf(p) ? [h('dt', {}, t('pl_ban')), h('dd', {class: 'row'}, h('span', {class: 'tag bad'}, banUntil(banOf(p))), h('span', {class: 'soft hint'}, t('grn_' + banOf(p).rule)), button(t('unban'), unbanKey(p.key), 'small', {'data-focus': 'unban'}))] : null,
    warningsOf(p).length ? [h('dt', {class: 'upper'}, t('pl_warnings')), h('dd', {class: 'warned-list'}, warningsOf(p).map((w) => h('div', {class: 'warned-row'}, h('span', {}, t('grn_' + w.rule)), h('span', {class: 'warned'}, w.of > 8 ? null : h('span', {class: 'dots', 'aria-hidden': 'true'}, Array.from({length: w.of}, (_, i) => h('i', {class: i < w.count ? 'on' : ''}))), h('b', {}, `${w.count} / ${w.of}`)),
      button(t('pl_pardon'), pardon(p, w.rule), 'small', {'data-focus': 'pardon-' + w.rule, 'aria-label': t('pl_pardon') + ': ' + t('grn_' + w.rule)}),
      h('span', {class: 'soft hint'}, w.rule === 'auto_ban' ? (w.count === w.of - 1 ? t('pl_warn_ban') + ' ' : '') : w.count >= w.of ? t('pl_warn_last') + ' ' : '', w.until ? t('pl_warn_until', new Date(w.until) - Date.now() < 86400000 ? clock(w.until) : when(w.until)) : t('pl_warn_never')))),
      warningsOf(p).length > 1 ? h('div', {class: 'warned-row'}, h('span'), h('span'), button(t('pl_pardon_every'), pardon(p), 'small', {'data-focus': 'pardon'})) : null)] : null,
    h('dt', {}, t('pl_note')), h('dd', {class: 'row'}, h('span', {class: 'note-text' + (p.note ? '' : ' soft')}, p.note || t('pl_no_note')), button(t('edit'), act(() => editNote(p)), 'small', {'data-focus': 'pn'})))),
  d ? h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('pl_addresses'))), h('div', {class: 'pl-list'}, addresses(p, d))) : null,
  d ? timeline(p, d) : h('section', {class: 'sheet'}, h('div', {class: 'empty'}, t('loading'))));
}

/* ---- search, bans, storage ---- */
function logQuery(more) {
  const L = S.log, p = new URLSearchParams();
  if (L.q.trim()) p.set('q', L.q.trim());
  if (L.who) p.set('who', L.who);
  if (L.groups.length) p.set('groups', L.groups.join(','));
  if (L.range === 'own') { for (const k of ['from', 'to']) if (L[k]) p.set(k, new Date(L[k]).toISOString().replace(/\.\d+/, '')); } else if (LOG_RANGES[L.range]) p.set('from', new Date(Date.now() - LOG_RANGES[L.range] * 3600e3).toISOString().replace(/\.\d+/, ''));
  for (const [k, v] of Object.entries(more || {})) p.set(k, v);
  return 'players/search?' + p;
}
let logTurn = 0;
async function loadLog() {
  const turn = ++logTurn, d = await api(logQuery());
  if (turn !== logTurn) return; // something else was asked for in the meantime
  Object.assign(S.log, d, {grown: false});
}
const showLog = () => { const box = $('log-found'); if (box) box.replaceWith(logFound()); };
function chatSearch() {
  const L = S.log, people = S.people.players.filter((p) => p.key !== NO_KEY).sort((a, b) => personName(a).localeCompare(personName(b)));
  const again = act(async () => { L.open = null; await loadLog(); showLog(); }), set = (o) => { Object.assign(L, o); drawView(); again(); };
  let wait = 0;
  if (!L.lines) loadLog().then(showLog).catch(() => {});
  const find = h('input', {type: 'search', id: 'log-find', class: 'log-find', placeholder: t('pl_search_ph'), 'aria-label': t('pl_search_ph'), value: L.q, autocomplete: 'off', oninput: (e) => { L.q = e.target.value; clearTimeout(wait); wait = setTimeout(again, 300); }, onkeydown: (e) => { if (e.key === 'Enter') { clearTimeout(wait); again(); } }});
  const who = h('select', {'aria-label': t('pl_log_who'), 'data-focus': 'log-who', onchange: (e) => { L.who = e.target.value; again(); }}, h('option', {value: ''}, t('pl_log_anyone')), people.map((p) => h('option', {value: p.key}, personName(p))));
  who.value = L.who;
  const day = (k) => h('label', {class: 'log-date'}, t('pl_log_' + k), h('input', {type: 'datetime-local', value: L[k], 'data-focus': 'log-' + k, onchange: (e) => { L[k] = e.target.value; again(); }}));
  const ago = (hours) => { const d = new Date(Date.now() - hours * 3600e3); return new Date(d - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16); };
  const chip = (g) => h('button', {type: 'button', class: 'chip g-' + g, 'aria-pressed': String(L.groups.includes(g)), 'data-focus': 'log-g-' + g, onclick: () => set({groups: L.groups.includes(g) ? L.groups.filter((x) => x !== g) : [...L.groups, g]})}, h('i', {class: 'dot'}), t('pl_log_g_' + g));
  return h('div', {class: 'stack'}, h('section', {class: 'sheet log-bar'},
    h('div', {class: 'log-row'}, find, who),
    h('div', {class: 'log-row'}, segment(L.range, [...Object.keys(LOG_RANGES), 'own'].map((k) => [k, t('pl_log_' + k)]), (v) => set(v === 'own' && !L.from ? {range: v, from: ago(LOG_RANGES[L.range] || 24), to: ''} : {range: v})), L.range === 'own' ? [day('from'), day('to')] : null),
    h('div', {class: 'chips'}, h('button', {type: 'button', class: 'chip', 'aria-pressed': String(!L.groups.length), 'data-focus': 'log-g-all', onclick: () => set({groups: []})}, t('pl_log_g_all')), LOG_GROUPS.map(chip))),
  logFound());
}
function logFound() {
  const L = S.log, days = [];
  if (!L.lines) return h('section', {class: 'sheet', id: 'log-found'}, h('div', {class: 'empty'}, t('loading')));
  const toggle = (m) => act(async () => { L.open = L.open && L.open.id === m.id ? null : {id: m.id, lines: await api('players/around?id=' + m.id)}; showLog(); });
  for (const m of L.lines.slice().reverse()) {
    const day = new Date(m.time).toLocaleDateString(locale(), {weekday: 'long', day: 'numeric', month: 'long', year: 'numeric'}), opened = L.open && L.open.id === m.id;
    if (!days.length || days[days.length - 1][0] !== day) days.push([day, []]);
    days[days.length - 1][1].push(logLine(m, {mark: L.q.trim(), open: toggle(m), opened}),
      opened ? h('div', {class: 'around'}, h('div', {class: 'row'}, h('b', {class: 'grow'}, t('pl_around')), h('button', {class: 'icon', type: 'button', 'aria-label': t('close'), title: t('close'), onclick: toggle(m)}, icon('close'))), h('div', {class: 'tls'}, L.open.lines.map((x) => logLine(x, {target: x.id === m.id})))) : null);
  }
  const filtered = L.q || L.who || L.groups.length || L.range !== 'all';
  return h('section', {class: 'sheet', id: 'log-found'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('pl_log_n', num(L.lines.length) + (L.more ? '+' : ''))), L.lines.length ? h('a', {class: 'btn small', href: 'api/' + logQuery({file: 1}), download: ''}, t('pl_log_file')) : null),
    days.length ? h('div', {class: 'timeline'}, days.map(([day, lines]) => [h('h3', {}, day), h('div', {class: 'tls'}, lines)])) : h('div', {class: 'empty'}, t(filtered ? 'pl_log_none' : 'pl_nothing_here')),
    L.more ? h('div', {class: 'empty'}, button(t('older'), act(async () => { const x = await api(logQuery({before: L.lines[0].id})); L.lines = x.lines.concat(L.lines); L.more = x.more; L.grown = true; showLog(); }), 'small', {'data-focus': 'log-older'})) : null);
}
function banList() {
  const unban = (b) => act(async () => { await api('action', {action: 'unban', value: b.index}); await loadPlayers(); drawView(); }, 'unbanned');
  const add = act(async () => { const r = await ask({title: t('pl_ban_new'), help: t('pl_ban_new_help'), ok: t('ban'), bad: true, fields: [h('label', {class: 'field'}, t('address'), h('input', {name: 'ip', required: true, maxlength: '45', placeholder: '203.0.113.7'})), reasonField()]}); if (!r) return; await api('action', {action: 'ban_address', value: r.ip.trim(), text: r.text}); toast(t('banned')); await loadPlayers(); drawView(); });
  const names = (b) => S.people.players.filter((p) => p.ips.includes(b.address));
  const auto = (b) => S.people.bans.find((x) => x.address && x.ip === b.address);
  const byKey = S.people.bans.filter((x) => !x.address).map((x) => h('tr', {}, h('td', {class: 'nowrap'}, h('span', {class: 'soft'}, t('pl_ban_key'))), h('td', {}, h('div', {class: 'row'}, h('button', {type: 'button', class: 'chip', onclick: act(() => pickPerson(x.key))}, x.name), h('span', {class: 'soft hint'}, banUntil(x)))), h('td', {class: 'num'}, button(t('unban'), unbanKey(x.key), 'small'))));
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('bans')), S.game.connected ? button(t('pl_ban_new'), add, 'small') : null),
    S.bans && S.bans.length || byKey.length ? h('div', {class: 'table'}, h('table', {}, h('tbody', {}, byKey, (S.bans || []).map((b) => h('tr', {oncontextmenu: contextMenu(() => [b.address, [t('unban'), unban(b)], [t('copy_address'), () => copyText(b.address)]])}, h('td', {class: 'nowrap'}, h('span', {class: 'ip'}, flag(b.address), h('code', {}, b.address))), h('td', {}, h('div', {class: 'row'}, names(b).map((p) => h('button', {type: 'button', class: 'chip', onclick: act(() => pickPerson(p.key))}, personName(p))), auto(b) ? h('span', {class: 'soft hint'}, banUntil(auto(b))) : null)), h('td', {class: 'num'}, button(t('unban'), unban(b), 'small'))))))) : h('div', {class: 'empty'}, t('no_bans')));
}
const TAGS = {admin: ['[Admin]', '[A]', '«A»', '©', '§'], moderator: ['[Mod]', '[M]', '«M»', '®', '¤'], trusted: ['[VIP]', '[+]', '«+»', '·', '™']};
/** Tags offered for a role of our own, made of its name. */
function ownTags(d) {
  const w = d.name.normalize('NFD').replace(/[^\p{Script=Latin}0-9]/gu, '').slice(0, 9), a = w.slice(0, 1).toUpperCase();
  return w ? [...new Set([`[${w}]`, `[${a}]`, `«${a}»`])] : [];
}
function roleList() {
  const d = S.people, save = (role, tag) => act(async () => { await api('players/tag', {role, tag: tag()}); await loadPlayers(); toast(t('saved')); drawView(); });
  const part = (r) => {
    const k = r.id, who = d.players.filter((p) => p.role === k), mine = d.tags[k] || '', sample = who.length ? personName(who[0]) : t('pl_tag_sample');
    const own = h('input', {type: 'text', maxlength: '12', value: mine, 'aria-label': t('pl_tag'), autocomplete: 'off', oninput: (e) => { shown.textContent = (e.target.value.trim() + ' ' + sample).trim(); }});
    const shown = h('span', {class: 'tag-sample'}, (mine + ' ' + sample).trim());
    const pick = (tag, label) => h('button', {type: 'button', class: 'tag-pick', 'aria-pressed': String(tag === mine), 'data-focus': `tag-${k}-${tag}`, onclick: save(k, () => tag)}, label || tag);
    return h('section', {class: 'role-part'}, h('div', {class: 'row'}, roleTag(k), h('span', {class: 'soft hint grow'}, t('pl_role_n', num(who.length))), button(t('edit'), act(() => editRole(r)), 'small', {'data-focus': 'role-' + k}), r.name ? button(t('delete'), act(() => deleteRole(r)), 'small bad', {'data-focus': 'role-del-' + k}) : null), h('p', {class: 'soft'}, roleAbout(r)),
      h('div', {class: 'row powers'}, h('span', {class: 'soft hint'}, t('pow_in_game')), powerChips(r.powers)),
      h('div', {class: 'row tag-row', role: 'group', 'aria-label': t('pl_tag')}, (TAGS[k] || ownTags(r)).map((x) => pick(x)), pick('', t('pl_tag_none'))),
      h('form', {class: 'row', onsubmit: (e) => { e.preventDefault(); save(k, () => own.value)(e); }}, own, h('button', {class: 'btn small'}, t('save')), h('span', {class: 'soft'}, t('pl_tag_shown')), shown),
      who.length ? h('div', {class: 'chips'}, who.map((p) => h('button', {type: 'button', class: 'chip', onclick: act(() => pickPerson(p.key))}, personName(p)))) : null);
  };
  return h('div', {class: 'stack'}, d.roles.some((r) => r.powers.length) || d.players.some((p) => p.has.length) ? powersNote() : null, h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('pl_roles')), button(t('role_new'), act(() => editRole(null)), 'small', {'data-focus': 'role-new'})), h('p', {class: 'pad soft'}, t('pl_roles_about')), d.roles.map(part)));
}
function storage() {
  const d = S.people, days = h('select', {'aria-label': t('pl_keep'), 'data-focus': 'keep', onchange: (e) => { const n = +e.target.value; act(async () => {
    const less = n && (!d.days || n < d.days);
    if (less && !await ask({title: t('pl_keep_title'), help: t('pl_keep_help', t('pl_days_' + n)), ok: t('save'), bad: true})) { drawView(); return; }
    await postPeople({action: 'days', days: n}, 'pl_saved');
  })(); }}, [7, 30, 90, 180, 365, 730, 0].map((n) => h('option', {value: n}, t('pl_days_' + n))));
  days.value = d.days;
  const wipe = (what) => act(async () => {
    const word = t('pl_word'), r = await ask({title: t('pl_wipe_' + what), help: t('pl_wipe_' + what + '_help'), ok: t('delete'), bad: true, fields: h('label', {class: 'field'}, t('pl_type', word), h('input', {name: 'word', autocomplete: 'off'})), check: (x) => (x.word.trim().toLowerCase() === word ? '' : t('pl_type', word))});
    if (!r) return;
    S.chat = []; S.log.lines = S.log.open = null; S.personData = null; if (what === 'all') { S.person = null; S.personPicked = false; }
    await postPeople({action: what}, 'pl_deleted');
  });
  const part = (title, help, control) => h('div', {class: 'store-part'}, h('div', {class: 'grow'}, h('b', {}, t(title)), h('div', {class: 'soft'}, help)), control);
  return h('div', {class: 'stack'}, h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('pl_storage'))),
    part('pl_stored', t('pl_stored_n', num(d.players.filter((p) => p.key !== NO_KEY).length), num(d.visits), num(d.lines)), null),
    part('pl_keep', t('pl_keep_about'), days),
    part('pl_wipe_chat', t('pl_wipe_chat_about'), button(t('pl_wipe_button'), wipe('chat'), 'bad', {'data-focus': 'wipe-chat'})),
    part('pl_wipe_all', t('pl_wipe_all_about'), button(t('pl_wipe_button'), wipe('all'), 'bad', {'data-focus': 'wipe-all'}))),
  h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('pl_what'))), h('ul', {class: 'pad plain-list what'}, ['pl_what_1', 'pl_what_2', 'pl_what_3', 'pl_what_4'].map((k) => h('li', {}, t(k))))));
}
PAGES.players = () => {
  const tab = (v) => { S.peopleTab = v; if (v === 'search') Object.assign(S.log, {lines: null, open: null}); drawView(); };
  const top = header(t('players'), segment(S.peopleTab, [['people', t('pl_people')], ['search', t('pl_search_tab')], ['roles', t('pl_roles')], ['bans', t('bans')], ['storage', t('pl_storage')]], tab));
  if (!S.people) return [top, offlineNote(), h('div', {class: 'empty'}, t('loading'))];
  return [top, offlineNote(), S.peopleTab === 'search' ? chatSearch() : S.peopleTab === 'roles' ? roleList() : S.peopleTab === 'bans' ? banList() : S.peopleTab === 'storage' ? storage() : h('div', {class: 'people-split' + (S.personPicked ? ' picked' : '')}, peopleList(), personCard())];
};
