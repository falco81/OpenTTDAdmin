'use strict';
/* Rules of the server: words for players and rules that the server keeps by itself. */

async function loadRules() { S.rules = await api('rules'); }
async function rulesDo(body) {
  try { await api('rules', body); } finally { await loadRules(); drawView(); }
}
const withValue = (fn) => (v) => act(() => fn(v))();
const FORGET = [5, 15, 30, 60, 180, 720, 1440, 10080, 43200, -1];
const WINDOWS = [1, 5, 10, 15, 30, 60, 180, 720, 1440];
const minutes = (n) => t(n < 60 ? 'gr_forget_min' : n < 1440 ? 'gr_forget_hours' : 'gr_forget_days', n < 60 ? n : n < 1440 ? n / 60 : n / 1440);
const BAN_WITHIN = [1, 7, 14, 30, 90, 180, 365], BAN_LENGTH = [1, 3, 7, 14, 30, 60, 90, 180, 365, -1];
const OFFENCES = ['bad_words', 'flood', 'real_name', 'team_names', 'name_changes', 'spectators'], isOn = (k) => S.rules.rules.find((r) => r.key === k).on;
const leadsToBan = (r) => r.on && isOn('auto_ban') && S.rules.rules.find((x) => x.bans).counts.includes(r.key);
const RULE_GROUPS = ['away', 'players', 'chat', 'votes', 'events', 'words'];
const ruleLang = () => (S.rules.lang === 'both' ? (LANG === 'cs' ? 'cs' : 'en') : S.rules.lang);
const ruleBody = (r, more) => ({action: 'rule', key: r.key, rule: {on: r.on, number: r.number || 0, words: r.words || '', text: r.text || '', forget: r.forget || 0, window: r.window || 0, within: r.within || 0, length: r.length || 0, counts: r.counts, options: r.options, save: r.save || '', from: r.from || '', server: r.server || '', ...more}});

/** Companies that a rule would delete right away. */
function overLimit(key, number) {
  const unit = {away_delete: 86400, empty_delete: 3600}[key], rule = (k) => S.rules.rules.find((x) => x.key === k), rich = rule('protect_rich');
  if (!unit) return [];
  return S.rules.companies.filter((c) => { const f = companyById(c.id); return f && !c.busy && !c.protected && !(key === 'away_delete' && rule('away_open').on && !f.open) && c.idle >= number * unit && !(rich.on && f.value >= rich.number) && (key !== 'empty_delete' || !total(f.vehicles)); }).map((c) => companyById(c.id).name);
}
async function agreeToDelete(r, number) {
  if (r.key === 'new_map') return ask({title: t('gr_on_title', t('grn_new_map')), help: t('gr_on_map'), ok: t('gr_on_ok'), bad: true});
  const over = overLimit(r.key, number);
  return ask({title: t('gr_on_title', t('grn_' + r.key)), help: t(r.key === 'one_company' ? 'gr_on_one' : 'gr_on_help'), ok: t('gr_on_ok'), bad: true,
    fields: r.key === 'one_company' ? null : h('div', {class: 'note' + (over.length ? ' bad' : '')}, over.length ? t('gr_on_now', over.join(', ')) : t('gr_on_nobody'))});
}
async function switchRule(r, on) {
  if (on && r.key === 'bad_words' && !r.words) { await changeRule({...r, on: true}); drawView(); return; }
  if (on && r.danger && !await agreeToDelete(r, r.number)) { drawView(); return; }
  await rulesDo(ruleBody(r, {on}));
}
/** The other numbers of a rule. The definition of an option has its limits, the rule its values. */
function optionFields(r, v, field) {
  const o = v.options, set = (k) => (e) => { o[k] = +e.target.value; }, rest = h('div', {class: 'stack', style: {gap: '18px'}});
  const pick = (d, items, more) => h('select', {onchange: (e) => { o[d.key] = +e.target.value; if (more) draw(); }}, items.map(([n, l]) => h('option', {value: n, selected: n === o[d.key]}, l)));
  const draw = () => rest.replaceChildren(...r.optionDefs.filter((d) => d.kind !== 'weekday' || o.every === 0).map((d) => field(t(`gro_${r.key}_${d.key}`),
    d.kind === 'choice' ? pick(d, d.choices.map((c, i) => [i, t('grc_' + c)]), true)
      : d.kind === 'weekday' ? pick(d, [1, 2, 3, 4, 5, 6, 0].map((n) => [n, weekdayName(n, 'long')]))
        : d.kind === 'clock' ? h('input', {type: 'time', required: true, value: `${String(Math.floor(o[d.key] / 60)).padStart(2, '0')}:${String(o[d.key] % 60).padStart(2, '0')}`, oninput: (e) => { const [a, b] = e.target.value.split(':'); if (b) o[d.key] = +a * 60 + +b; }})
          : h('input', {type: 'number', required: true, min: String(d.limits[1]), max: String(d.limits[2]), value: String(o[d.key]), oninput: set(d.key)}),
    TEXT[`grh_${r.key}_${d.key}`] ? t(`grh_${r.key}_${d.key}`) : null)));
  draw();
  return [rest];
}
const contestValue = (what, n) => (what === 0 ? (n >= 0 ? '+' : '') + money(n) : what === 3 ? `${n} / 1000` : num(Math.max(0, n)));
function contestSheet() {
  const c = S.rules.contest, kinds = S.rules.rules.find((r) => r.key === 'contest').optionDefs[0].choices, name = (w) => t('grc_' + kinds[w]);
  if (!c.firms && !c.past.length) return null;
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('gr_contest')), c.firms ? h('span', {class: 'soft'}, t('gr_contest_end', when(c.end))) : null),
    c.firms ? h('p', {class: 'pad soft hint'}, name(c.what)) : null,
    c.firms ? (c.firms.length ? h('div', {class: 'table'}, h('table', {}, h('tbody', {}, c.firms.map((f, i) => h('tr', {}, h('td', {class: 'nowrap', style: {width: '1%'}}, `${i + 1}.`), h('td', {}, companyById(f.id) ? h('div', {class: 'co'}, livery(companyById(f.id)), h('span', {}, f.name)) : f.name), h('td', {class: 'num'}, contestValue(c.what, f.points))))))) : h('div', {class: 'empty'}, t('no_companies'))) : null,
    c.past.length ? [h('p', {class: 'pad soft hint'}, t('gr_contest_past')), h('div', {class: 'table'}, h('table', {}, h('tbody', {}, c.past.map((p) => h('tr', {}, h('td', {class: 'nowrap'}, when(p.end)), h('td', {}, name(p.what)), h('td', {}, p.firms.map((f, i) => h('div', {}, i ? `${i + 1}. ${f.name}` : h('b', {}, `1. ${f.name}`), ' ', h('span', {class: 'soft'}, contestValue(p.what, f.points)))))))))) ] : null);
}
/** What the next map will be like. The same settings are among those of new games. */
const MAP_SETTINGS = ['map_x', 'map_y', 'landscape', 'starting_year', 'land_generator', 'tgen_smoothness', 'variety', 'amount_of_rivers', 'tree_placer', 'snow_coverage', 'desert_coverage'].map((k) => 'game_creation.' + k).concat(['terrain_type', 'quantity_sea_lakes', 'number_towns', 'industry_density', 'max_loan', 'vehicle_breakdowns', 'construction_cost', 'vehicle_costs', 'disasters', 'economy'].map((k) => 'difficulty.' + k));
function nextMapSheet() {
  const r = S.rules.rules.find((x) => x.key === 'new_map'), life = S.rules.life, next = S.settings && S.settings.next, meta = S.meta && S.meta.settings;
  const list = next && meta ? MAP_SETTINGS.map((n) => meta.find((e) => e.name === n)).filter((e) => e && e.name in next) : [], open = S.nextMap === undefined ? r.on : S.nextMap;
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('nm_title')), r.from ? null : button(t(open ? 'nm_hide' : 'nm_show'), () => { S.nextMap = !open; drawView(); }, 'small', {'data-focus': 'nm-show', 'aria-expanded': String(open)})),
    h('div', {class: 'pad stack', style: {gap: '8px'}}, S.rules.map ? h('div', {class: 'note bad'}, t('gr_map_at', when(S.rules.map))) : null,
      life ? h('div', {class: 'soft hint'}, t('nm_life', new Date(life.date).toLocaleDateString(LANG === 'cs' ? 'cs-CZ' : 'en-GB', {timeZone: 'UTC'}), when(life.began))) : null,
      h('div', {}, r.from ? t('nm_starts_save', fromName(r.from)) : t('nm_starts_random')),
      r.from ? null : h('div', {class: 'row'}, button(t('nm_all'), () => { S.target = 'next'; go('settings'); }, 'small'), button(t('nm_mods'), () => go('mods'), 'small'))),
    open && !r.from ? (list.length ? list.map((e) => safeOption(e, 'next')) : h('div', {class: 'empty'}, t(S.game.connected ? 'working' : 'offline_help'))) : null);
}
function serverNameField(v) {
  const input = h('input', {type: 'text', id: 'nm-server', maxlength: '79', style: {width: '100%'}, value: v.server, placeholder: t('nm_server_none'), oninput: (e) => { v.server = e.target.value.trim(); }});
  const now = S.game.server || '', wish = /no (map )?restart/i.test(now) ? now.replace(/no (map )?restart/i, '{restart}') : `${now} ({restart})`;
  return h('div', {class: 'field'}, h('label', {for: 'nm-server'}, h('b', {}, t('nm_server'))), h('div', {class: 'row'}, h('div', {class: 'grow'}, input), v.server || !now ? null : button(t('nm_server_fill'), () => { input.value = v.server = wish; }, 'small')), h('span', {class: 'soft hint'}, t('nm_server_help')));
}
async function changeRule(r) {
  const v = {number: r.number, words: r.words || '', text: r.text || '', forget: r.forget || 0, window: r.window || 0, within: r.within || 0, length: r.length || 0, counts: r.counts, options: {...r.options}, save: r.save || '', from: r.from || '', server: r.server || ''}, box = h('div', {class: 'stack', style: {gap: '18px'}});
  const days = (list, key) => h('select', {onchange: (e) => { v[key] = +e.target.value; }}, list.map((n) => h('option', {value: n, selected: n === v[key]}, n < 0 ? t('gr_forever') : t('gr_forget_days', n))));
  const saves = r.key === 'new_map' ? (await api('saves')).filter((s) => !s.auto && s.name !== 'before-load.sav').map((s) => s.name) : [];
  if (r.key === 'new_map') await loadAddons();
  const maps = r.key === 'new_map' ? S.addons.files.filter((f) => isMapKind(f.type)).map((f) => `${f.type}:${f.id}`) : [];
  let wrong = '';
  const field = (label, control, help) => h('label', {class: 'field'}, h('b', {}, label), control, help ? h('span', {class: 'soft hint'}, help) : null);
  for (;;) {
    box.replaceChildren(...[wrong ? h('div', {class: 'note bad', role: 'alert'}, wrong) : null,
      TEXT['grx_' + r.key] ? h('p', {class: 'soft'}, t('grx_' + r.key)) : null,
      r.unit ? field(t(TEXT['grl_' + r.key] ? 'grl_' + r.key : r.bans ? 'gr_strikes' : r.key === 'bad_words' || r.key === 'team_names' ? 'gr_warnings' : r.windows ? 'gr_changes' : 'gr_unit_' + r.unit), h('input', {type: 'number', required: true, min: String(r.limits[1]), max: String(r.limits[2]), value: String(v.number), oninput: (e) => { v.number = +e.target.value; }})) : null,
      ...(r.options ? optionFields(r, v, field) : []),
      r.key === 'new_map' ? field(t('nm_from'), h('select', {onchange: (e) => { v.from = e.target.value; }}, h('option', {value: ''}, t('nm_random')), [...new Set([...(v.from ? [v.from] : []), ...saves, ...maps])].map((n) => h('option', {value: n, selected: n === v.from}, isMapFrom(n) ? fromName(n) : t('nm_save', fromName(n))))), t('nm_from_help')) : null,
      r.key === 'new_map' ? field(t('nm_backup'), h('input', {type: 'text', maxlength: '60', placeholder: 'before-new-map', value: v.save, oninput: (e) => { v.save = e.target.value.trim(); }}), t('nm_backup_help')) : null,
      r.key === 'new_map' ? serverNameField(v) : null,
      r.bans ? h('fieldset', {class: 'field offences'}, h('legend', {}, h('b', {}, t('gr_counts'))), h('div', {class: 'offence-list'}, OFFENCES.map((k) => h('label', {}, h('span', {class: 'grow'}, t('grn_' + k)), isOn(k) ? null : h('span', {class: 'tag'}, t('gr_rule_off')), h('span', {class: 'switch'}, h('input', {type: 'checkbox', checked: v.counts.includes(k), onchange: (e) => { v.counts = OFFENCES.filter((x) => (x === k ? e.target.checked : v.counts.includes(x))); }}), h('span'))))), h('span', {class: 'soft hint'}, t('gr_counts_help'))) : null,
      r.bans ? field(t('gr_within'), days(BAN_WITHIN, 'within'), t('gr_within_help')) : null,
      r.bans ? field(t('gr_length'), days(BAN_LENGTH, 'length'), t('gr_length_help')) : null,
      r.windows ? field(t('gr_window'), h('select', {onchange: (e) => { v.window = +e.target.value; }}, WINDOWS.map((n) => h('option', {value: n, selected: n === v.window}, minutes(n))))) : null,
      r.warns ? field(t('gr_forget'), h('select', {onchange: (e) => { v.forget = +e.target.value; }}, FORGET.map((n) => h('option', {value: n, selected: n === v.forget}, n < 0 ? t('gr_forget_never') : minutes(n)))), t('gr_forget_help')) : null,
      r.takes_words ? field(t('gr_words'), h('textarea', {rows: '7', maxlength: '2000', oninput: (e) => { v.words = e.target.value; }}, v.words), t('gr_words_help')) : null,
      r.quiet ? null : field(t('gr_text'), h('textarea', {rows: '3', maxlength: '200', placeholder: r.standard[ruleLang()], oninput: (e) => { v.text = e.target.value; }}, v.text), t('gr_text_help'))].filter(Boolean));
    if (!await ask({title: t('grn_' + r.key), ok: t('save'), wide: true, fields: box})) return;
    if (r.on && r.danger && overLimit(r.key, v.number).length && !await agreeToDelete(r, v.number)) return;
    try { await rulesDo(ruleBody(r, v)); toast(t('saved')); return; } catch (e) { wrong = e.message; } // the dialog opens again with everything in it
  }
}
const saveOwn = (own) => rulesDo({action: 'own', own});
async function changeOwn(i) {
  const own = S.rules.own, old = own[i];
  let text = old ? old.text : '', wrong = '';
  for (;;) {
    const d = await ask({title: t(old ? 'gr_own_title' : 'gr_own_add'), ok: t('save'), wide: true, first: 'textarea', fields: h('div', {class: 'stack'}, wrong ? h('div', {class: 'note bad', role: 'alert'}, wrong) : null, h('textarea', {rows: '3', maxlength: '200', required: true, 'aria-label': t('gr_own_title'), oninput: (e) => { text = e.target.value; }}, text))});
    if (!d) return;
    try { await saveOwn(old ? own.map((x, n) => (n === i ? {...x, text} : x)) : [...own, {on: true, text}]); return; } catch (e) { wrong = e.message; }
  }
}
function moveOwn(i, by) { const own = [...S.rules.own], [x] = own.splice(i, 1); own.splice(i + by, 0, x); return saveOwn(own); }

function ruleNote(r) {
  if (!r.on) return null;
  if (r.key === 'new_map' && S.rules.no_save) return t('nm_no_save');
  if (!r.useful) return t(r.bans ? 'gr_needs_chat' : r.key === 'away_claim' ? 'gr_needs_open' : r.key === 'new_map' ? 'gr_needs_goal' : r.key === 'owner_notice' ? 'gr_needs_away' : 'gr_needs_delete');
  return r.script && S.game.connected && !S.game.script ? t('gr_needs_script') : null;
}
function ruleRow(r) {
  const note = ruleNote(r), name = t('grn_' + r.key);
  return h('div', {class: 'rule flat' + (r.on ? ' on' : '')}, toggle(r.on, name, withValue((v) => switchRule(r, v)), 'gr-' + r.key),
    h('div', {class: 'grow rule-main'}, h('div', {class: 'row', style: {gap: '8px'}}, h('b', {}, name), r.danger ? h('span', {class: 'tag temporary'}, t(r.key === 'new_map' ? 'gr_ends_map' : 'gr_deletes')) : null, leadsToBan(r) ? h('span', {class: 'tag'}, t('gr_leads')) : null), h('div', {class: 'rule-text'}, r.sentence[ruleLang()]), note ? h('div', {class: 'bad-text hint'}, note) : null),
    button(t('edit'), act(() => changeRule(r)), 'small', {'data-focus': 'gre-' + r.key}));
}
function ownRow(o, i, all) {
  return h('div', {class: 'rule flat' + (o.on ? ' on' : '')}, toggle(o.on, o.text, withValue((v) => saveOwn(all.map((x, n) => (n === i ? {...x, on: v} : x)))), 'gro-' + i), h('div', {class: 'grow rule-main'}, h('div', {class: 'rule-text'}, o.text)),
    button(t('edit'), act(() => changeOwn(i)), 'small', {'data-focus': 'groe-' + i}),
    more(() => [o.text.slice(0, 40), i > 0 ? [t('mod_up'), () => moveOwn(i, -1)] : false, i < all.length - 1 ? [t('mod_down'), () => moveOwn(i, 1)] : false, [t('remove'), () => saveOwn(all.filter((_, n) => n !== i)), 'bad']], 'grom-' + i));
}
function rulesCompanies() {
  const list = S.rules.companies.filter((c) => companyById(c.id)).sort((a, b) => b.idle - a.idle);
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('gr_companies'))), list.length ? [h('p', {class: 'pad soft hint'}, t('gr_protect_help')), h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, ['company', 'gr_owner', 'gr_alone', 'gr_next', 'gr_protect'].map((k) => h('th', {}, t(k))))), h('tbody', {}, list.map((c) => {
    const f = companyById(c.id);
    return h('tr', {}, h('td', {}, h('div', {class: 'co'}, livery(f), h('span', {}, f.name), companyTags(f))), h('td', {}, c.owners.join(', ') || '–'), h('td', {class: 'nowrap'}, c.busy ? t('gr_busy') : duration(c.idle)),
      h('td', {}, c.rule ? t('gr_n_' + c.rule, c.in > 0 ? duration(c.in) : t('gr_now')) : t('gr_nothing')), h('td', {}, toggle(c.protected, `${t('gr_protect')}: ${f.name}`, withValue((v) => rulesDo({action: 'protect', company: c.id, on: v})), 'grp-' + c.id)));
  }))))] : h('div', {class: 'empty'}, t('no_companies')));
}
PAGES.rules = () => {
  const head = [header(t('rules')), offlineNote()], R = S.rules;
  if (!R) return [...head, h('div', {class: 'empty'}, t('loading'))];
  const group = (g) => h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('grg_' + g)), h('span', {class: 'soft'}, t('rules_on', R.rules.filter((r) => r.group === g && r.on).length, R.rules.filter((r) => r.group === g).length))),
    h('p', {class: 'pad soft hint'}, t('grh_' + g)), R.rules.filter((r) => r.group === g).map(ruleRow));
  return [...head, h('p', {class: 'soft', style: {margin: '0 0 18px', maxWidth: '80ch'}}, t('gr_intro')), h('div', {class: 'split'},
    h('div', {class: 'stack'}, RULE_GROUPS.map((g) => [group(g), g === 'away' ? rulesCompanies() : g === 'events' ? [contestSheet(), nextMapSheet()] : null]),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('gr_own')), button(t('gr_own_add'), act(() => changeOwn(-1)), 'small go', {'data-focus': 'grown'})), h('p', {class: 'pad soft hint'}, t(R.own.length ? 'gr_own_help' : 'gr_own_none')), R.own.map(ownRow))),
    h('div', {class: 'stack'},
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('gr_preview')), R.text ? button(t('gr_copy'), act(() => copyText(R.text)), 'small', {'data-focus': 'grcopy'}) : null), h('div', {class: 'pad stack', style: {gap: '14px'}},
        h('div', {class: 'field'}, h('b', {}, t('gr_lang')), h('div', {}, segment(R.lang, [['cs', 'Čeština'], ['en', 'English'], ['both', t('gr_lang_both')]], withValue((v) => rulesDo({action: 'lang', lang: v}))))),
        h('div', {class: 'rules-text' + (R.text ? '' : ' soft')}, R.text || t('gr_none')), R.text.length > 900 ? h('p', {class: 'soft hint'}, t('gr_long')) : null)),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('gr_uses'))), h('p', {class: 'pad soft hint'}, t('gr_uses_help')),
        R.uses.map((u) => h('div', {class: 'rule flat' + (u.on ? ' on' : '')}, toggle(u.on, t('ev_' + u.event), withValue((v) => rulesDo({action: 'use', event: u.event, on: v})), 'gru-' + u.event), h('div', {class: 'grow rule-main'}, h('b', {}, t('ev_' + u.event))),
          button(t('edit'), act(async () => { S.msgTab = 'auto'; go('messages'); }), 'small', {'data-focus': 'grue-' + u.event})))),
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('gr_log'))), R.log.length ? h('div', {class: 'table'}, h('table', {}, h('tbody', {}, R.log.map((a) => h('tr', {}, h('td', {class: 'nowrap'}, when(a.time)), h('td', {}, t('a_' + a.action)), h('td', {class: 'msg-cell'}, a.detail)))))) : h('div', {class: 'empty'}, t('gr_log_none')))))];
};
