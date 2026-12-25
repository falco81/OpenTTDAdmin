'use strict';
/* World: towns, industries, stations and signs of the running game. */

const WORLD_TABS = ['towns', 'industries', 'stations', 'signs'];
async function loadWorld() { if (S.game.script) { const k = S.worldTab; S.world[k] = await api('world?list=' + k); } }
/** Carries out one change and shows its effect. */
async function change(op, more, done) {
  if (!needEditing()) return;
  await api('world', {op, ...more});
  toast(t(done || 'world_done'));
  mapChanged();
  if (S.view === 'world') { await new Promise((r) => setTimeout(r, 300)); await loadView(); }
}
const textField = (value, max, label) => h('label', {class: 'field'}, t(label || 'name'), h('input', {name: 'value', value: value || '', maxlength: String(max || 30), required: true}));
async function askText(op, item, title, value) { const r = await ask({title, ok: t('save'), fields: textField(value)}); if (r) await change(op, {item, value: r.value}); }

const townItems = (o) => [o.n,
  [t('show_on_map'), () => showOnMap(o.x, o.y)], null,
  [t('rename'), () => askText('town_name', o.i, t('rename_title', o.n), o.n)],
  [t('town_expand'), async () => { const r = await ask({title: t('town_expand_title', o.n), help: t('town_expand_help'), ok: t('town_expand'), fields: h('label', {class: 'field'}, t('houses_to_add'), h('input', {name: 'value', type: 'number', min: '1', max: '500', value: '20', required: true}))}); if (r) await change('town_expand', {item: o.i, value: +r.value}); }],
  [t('town_growth'), async () => {
    const how = h('select', {name: 'how'}, h('option', {value: '-1'}, t('growth_normal')), h('option', {value: '0'}, t('growth_none')), h('option', {value: 'x'}, t('growth_days')));
    const days = h('label', {class: 'field', hidden: true}, t('days'), h('input', {name: 'days', type: 'number', min: '1', max: '880', value: '10'}));
    how.addEventListener('change', () => { days.hidden = how.value !== 'x'; });
    const r = await ask({title: t('town_growth_title', o.n), ok: t('save'), fields: [h('label', {class: 'field'}, t('town_growth'), how), days]});
    if (r) await change('town_growth', {item: o.i, value: r.how === 'x' ? +r.days : +r.how});
  }],
  S.companies.length ? [t('town_rating'), async () => { const r = await ask({title: t('town_rating_title', o.n), help: t('town_rating_help'), ok: t('save'), fields: [h('label', {class: 'field'}, t('company'), companySelect('company')), h('label', {class: 'field'}, t('rating_change'), h('input', {name: 'value', type: 'number', min: '-2000', max: '2000', value: '500', required: true}))]}); if (r) await change('town_rating', {item: o.i, company: +r.company, value: +r.value}); }] : false,
  S.companies.length ? [t('town_action'), async () => { const r = await ask({title: t('town_action_title', o.n), help: t('town_action_help'), ok: t('run'), fields: [h('label', {class: 'field'}, t('company'), companySelect('company')), h('label', {class: 'field'}, t('action'), h('select', {name: 'value'}, [0, 1, 2, 3, 4, 5, 6].map((i) => h('option', {value: String(i)}, t('ta_' + i)))))]}); if (r) await change('town_action', {item: o.i, company: +r.company, value: +r.value}); }] : false];

const industryItems = (o) => [o.n,
  [t('show_on_map'), () => showOnMap(o.x, o.y)], null,
  [t('industry_level'), async () => { const r = await ask({title: t('industry_level_title', o.n), help: t('industry_level_help'), ok: t('save'), fields: h('label', {class: 'field'}, t('industry_level'), h('select', {name: 'value'}, [4, 8, 16, 32, 64, 128].map((v) => h('option', {value: String(v), selected: v === o.l}, (v * 100 / 16) + ' %'))))}); if (r) await change('industry_level', {item: o.i, value: +r.value}); }],
  [t('industry_flags'), async () => {
    const r = await ask({title: t('industry_flags_title', o.n), ok: t('save'), fields: [1, 2, 4, 8].map((b, i) => h('label', {class: 'row'}, h('input', {type: 'checkbox', name: 'f' + b, checked: !!(o.f & b)}), t('industry_flag_' + i)))});
    if (r) await change('industry_flags', {item: o.i, value: [1, 2, 4, 8].reduce((a, b) => a + (r['f' + b] ? b : 0), 0)});
  }]];
const stationItems = (o) => [o.n,
  [t('show_on_map'), () => showOnMap(o.x, o.y)], companyById(o.o) ? [t('open_company', companyName(o.o)), () => pickCompany(o.o)] : false, null,
  [t('rename'), () => askText('station_name', o.i, t('rename_title', o.n), o.n), '', !companyById(o.o)]];
const signItems = (o) => [o.n || t('sign'),
  [t('show_on_map'), () => showOnMap(o.x, o.y)], null, [t('rename'), () => askText('sign_name', o.i, t('rename_title', o.n), o.n)], [t('remove'), () => change('sign_remove', {item: o.i}), 'bad']];

async function sendNews() {
  if (!needEditing()) return;
  const r = await ask({title: t('news'), help: t('news_help'), ok: t('send'), fields: h('label', {class: 'field'}, t('message'), h('textarea', {name: 'value', maxlength: '200', rows: '3', required: true}))});
  if (r) { await api('world', {op: 'news', value: r.value}); toast(t('news_sent')); }
}
PAGES.world = () => {
  const k = S.worldTab, rows = S.world[k];
  const text = (key, label, get) => [key, label, 'text', get], count = (key, label, get, show) => [key, label, 'num', get, show || num];
  const setup = {
    towns: [[text('n', 'name', (o) => o.n + (o.c ? ' ★' : '')), count('p', 'population', (o) => o.p), count('h', 'houses', (o) => o.h), count('g', 'growth_every', (o) => o.g, (v) => (v === 65535 ? t('never') : t('n_days', num(v))))], townItems, 'no_towns'],
    industries: [[text('n', 'name', (o) => o.n), ['m', 'last_month', 'text', (o) => o.m.map((c) => `${c[0]}: ${num(c[1])} (${c[2]} %)`).join(', ') || '–'], count('l', 'industry_level', (o) => o.l * 100 / 16, (v) => num(v) + ' %')], industryItems, 'no_industries'],
    stations: [[text('n', 'name', (o) => o.n), ['o', 'company', 'node', (o) => companyName(o.o) || '–', (o) => (companyById(o.o) ? companyTag(o.o) : '–')], text('k', 'kind', (o) => ['trains', 'trucks', 'buses', 'aircraft', 'ships'].filter((x, i) => o.k & (1 << i)).map((x) => t(x)).join(', '))], stationItems, 'no_stations'],
    signs: [[text('n', 'sign_text', (o) => o.n), text('at', 'place', (o) => `${o.x} × ${o.y}`)], signItems, 'no_signs']
  }[k];
  const find = h('input', {type: 'search', id: 'world-find', placeholder: t('search_name'), 'aria-label': t('search_name'), value: S.worldFind, oninput: (e) => { S.worldFind = e.target.value; const p = e.target.selectionStart; drawView(); $('world-find').focus(); $('world-find').setSelectionRange(p, p); }});
  const q = plainText(S.worldFind.trim());
  return [header(t('world'), S.game.script ? button(t('news'), act(sendNews), '', {'data-focus': 'news'}) : null), offlineNote(), editingNote(), S.game.script ? h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('div', {class: 'grow'}, segment(k, WORLD_TABS.map((x) => [x, t(x)]), (v) => { S.worldTab = v; drawView(); loadView().catch(report); })), find, button(t('refresh'), act(loadView), 'small', {'data-focus': 'wref'})),
    rows ? dataTable(k, q ? rows.filter((o) => plainText(o.n).includes(q)) : rows, setup[0], setup[1], setup[2]) : h('div', {class: 'empty'}, t('working'))) : null];
};
