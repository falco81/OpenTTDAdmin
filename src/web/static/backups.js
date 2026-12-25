'use strict';
/* ---- backups of OpenTTDAdmin and of the OpenTTD server ---- */
const KINDS = {folder: ['folder', 'bk_folder'], sftp: ['terminal', 'SFTP'], scp: ['terminal', 'SCP'], ftps: ['lock', 'FTPS'], ftp: ['network', 'FTP'], smb: ['share', 'SMB']};
const kindName = (k) => (k === 'folder' ? t('bk_folder') : KINDS[k][1]);
const kindIcon = (k) => h('span', {class: 'kind-icon', 'aria-hidden': 'true'}, icon(KINDS[k][0]));
const bk = (action, more) => api('backups', {action, ...more});
const bkDo = (action, more, done) => act(async () => { await bk(action, more); if (done) toast(t(done)); await loadBackups(); drawView(); });
const runOk = (r) => !r.error && !(r.targets || []).some((x) => x.error);
let backupTimer = null, waiting = null, following = 0; // the number of the work whose end is awaited, -1 for the next one

async function loadBackups() {
  S.backups = await api('backups');
  refreshTop();
  const j = S.backups.job;
  if (j.running) following = j.id; else if (following && (following === -1 || following === j.id)) { following = 0; jobDone(j); return; }
  watchBackup();
}
/** Follows a running work and draws only its progress, so that nobody is disturbed while typing. */
function watchBackup() {
  clearTimeout(backupTimer);
  if (!S.backups || !S.backups.job.running) return;
  backupTimer = setTimeout(async () => {
    const kind = S.backups.job.kind;
    try {
      const j = await bk('job');
      S.backups.job = j;
      const box = $('backup-job'); if (box) box.replaceChildren(jobProgress(j));
      if (!j.running) { if (following === j.id) { following = 0; await jobDone(j); } return; }
    } catch (e) {
      // A restore signs everybody out, and the web service restarts at its end.
      if (!S.me) { if (kind === 'restore') toast(t('bk_restored_login')); return; }
    }
    watchBackup();
  }, 1000);
}
async function jobDone(j) {
  const w = waiting; waiting = null;
  if (j.restart && j.ok) { toast(t('bk_restored_login')); setTimeout(() => location.reload(), 9000); return; }
  if (j.kind === 'restore' && j.ok) toast(t('bk_restored'));
  if (j.kind === 'check' && j.ok) toast(t('bk_check_good'));
  if (j.kind === 'run' && j.ok) toast(t('bk_run_good'));
  if (!j.ok) toast(errorText(j), true);
  try { await loadBackups(); } catch (e) { report(e); }
  if (S.view === 'backups') refreshView();
  if (w) w(j);
}
/** Starts a work and waits for its end. */
async function job(action, more) {
  await bk(action, more);
  const end = new Promise((r) => { waiting = r; });
  following = -1;
  await loadBackups(); drawView();
  return end;
}
function jobProgress(j) {
  const text = t('bks_' + j.step, j.what || '');
  return h('div', {class: 'stack', style: {gap: '8px'}}, h('div', {class: 'row', role: 'status'}, h('b', {class: 'grow'}, j.step ? text : t('working')), j.whole ? h('span', {class: 'soft'}, t('bk_step', j.done, j.whole)) : null),
    h('div', {class: 'busy-bar'}, h('i', {style: {width: `${j.whole ? Math.max(6, (j.done - 0.5) / j.whole * 100) : 6}%`}})));
}
const save = (name, text) => { const a = h('a', {href: URL.createObjectURL(new Blob([text])), download: name}); a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 5000); };
const pick = (accept, use) => { const i = h('input', {type: 'file', accept, onchange: () => { if (i.files[0]) act(() => use(i.files[0]))(); }}); i.click(); };

/* ---- the page ---- */
function hero() {
  const b = S.backups, j = b.job, last = b.runs[0], tried = b.trials[0], on = b.targets.filter((x) => x.enabled).length, busy = j.running;
  const ready = b.hasPassword && on > 0;
  const [cls, title] = !b.hasPassword ? ['warn', 'bk_need_password'] : !on ? ['warn', 'bk_need_place'] : !last ? ['warn', 'bk_never'] : runOk(last) ? ['good', 'bk_good'] : ['bad', last.error ? 'bk_bad' : 'bk_partly'];
  const fact = (label, value, c) => h('div', {}, h('dt', {}, t(label)), h('dd', {class: c || null}, value));
  const plan = b.settings.plan;
  return h('section', {class: 'sheet hero ' + cls}, h('div', {class: 'pad stack', style: {gap: '14px'}},
    h('h2', {}, t(title)),
    last && last.error && ready ? h('div', {class: 'bad-text'}, errorText(last)) : null,
    h('dl', {class: 'hero-facts'},
      fact('bk_last', last ? `${when(last.time)}${last.size ? ' · ' + size(last.size) : ''}` : t('never')),
      fact('bk_next', b.next ? when(b.next) : t('bk_no_plan'), plan.every === 'off' ? 'warn-text' : null),
      fact('bk_locked', t(b.hasPassword ? 'bk_locked_yes' : 'bk_locked_no'), b.hasPassword ? 'good-text' : 'bad-text'),
      fact('bk_places', t('bk_places_on', on, b.targets.length)),
      fact('bk_tried', tried ? `${t(tried.ok ? 'bk_ok' : 'bk_not_ok')} · ${when(tried.time)}` : t('never'), tried ? (tried.ok ? 'good-text' : 'bad-text') : null)),
    h('div', {id: 'backup-job'}, busy ? jobProgress(j) : null),
    h('div', {class: 'row'},
      button(t('bk_now'), bkDo('run'), 'go', {disabled: busy || !ready, 'data-focus': 'bknow'}),
      button(t('bk_try_newest'), bkDo('check'), '', {disabled: busy || !ready, 'data-focus': 'bktry'}),
      button(t('bk_here'), act(async () => download(await job('make'))), '', {disabled: busy || !b.hasPassword, 'data-focus': 'bkhere'}),
      button(t('bk_from_file'), act(fromFile), '', {disabled: busy, 'data-focus': 'bkfile'}),
      button(t('bk_guide'), act(guide), '', {'data-focus': 'bkguide'}))));
}
function download(j) { if (j.ok && j.token) h('a', {href: `api/backups/file?token=${j.token}`, download: j.file}).click(); }
function trials() {
  const list = S.backups.trials;
  if (!list.length) return null;
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('bk_trials')), button(t('bk_clear'), bkDo('forget', {name: 'trials'}), 'small', {'data-focus': 'bkct'})),
    list.map((x) => h('details', {class: 'trial', open: !x.ok && x === list[0]}, h('summary', {}, h('b', {class: x.ok ? 'good-text' : 'bad-text'}, t(x.ok ? 'bk_ok' : 'bk_not_ok')), h('span', {class: 'file-name'}, x.file || '–'), h('span', {class: 'soft'}, [x.target, when(x.time), x.by === 'plan' ? t('bk_plan') : x.by].filter(Boolean).join(' · '))),
      h('ul', {}, x.checks.map((c) => h('li', {class: c.ok ? null : 'bad-text'}, `${c.ok ? '✓' : '✗'} ${t('bkc_' + c.what)}`, c.detail ? h('span', {class: 'soft'}, ' ' + (c.ok ? c.detail : checkDetail(c.detail))) : null))))));
}
const checkDetail = (d) => { const [, code, rest] = /^(\w+):?\s*([^]*)$/.exec(d) || []; return TEXT['e_' + code] ? errorText({error: code, detail: rest}) : d; };

/** When, how many and the password. Every change is saved at once. */
function planSheet() {
  const b = S.backups, s = b.settings, p = s.plan;
  const change = (values) => act(async () => { await bk('settings', {settings: {...s, ...values}}); await loadBackups(); drawView(); }, 'saved')();
  const plan = (values) => change({plan: {...p, ...values}});
  const field = (label, control, help) => h('label', {class: 'field'}, h('b', {}, t(label)), control, help ? h('span', {class: 'soft hint'}, help) : null);
  const choose = (id, value, options, set) => h('select', {'data-focus': 'bkp' + id, onchange: (e) => set(e.target.value)}, options.map(([v, text]) => h('option', {value: v, selected: String(v) === String(value)}, text)));
  const number = (id, value, min, max, set) => h('input', {type: 'number', min, max, required: true, value: String(value), 'data-focus': 'bkp' + id, onchange: (e) => { if (e.target.reportValidity()) set(+e.target.value); }});
  const weekday = (d) => new Date(Date.UTC(2023, 0, 1 + d)).toLocaleDateString(locale(), {weekday: 'long', timeZone: 'UTC'});
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('bk_when'))), h('div', {class: 'pad fields3'},
    field('plan_every', choose('every', p.every, [['off', t('plan_off')], ['day', t('plan_day')], ['week', t('plan_week')]], (v) => plan({every: v})), t('bk_every_help')),
    p.every === 'week' ? field('plan_weekday', choose('day', p.day, [1, 2, 3, 4, 5, 6, 0].map((d) => [d, weekday(d)]), (v) => plan({day: +v}))) : null,
    p.every === 'off' ? null : field('time', h('input', {type: 'time', required: true, value: p.time, 'data-focus': 'bkptime', onchange: (e) => { if (e.target.value) plan({time: e.target.value.slice(0, 5)}); }}), t('plan_zone', b.now, b.zone)),
    field('bk_keep', number('keep', s.keep, 1, 1000, (v) => change({keep: v})), t('bk_keep_help')),
    field('bk_days', number('days', s.keepDays, 0, 3650, (v) => change({keepDays: v})), t('bk_days_help')),
    field('bk_verify', choose('verify', s.verify, [['off', t('plan_off')], ['after', t('bk_verify_after')], ['week', t('bk_verify_week')]], (v) => change({verify: v})), t('bk_verify_help')),
    h('div', {class: 'field'}, h('b', {}, t('bk_autosaves')), toggle(s.autosaves, t('bk_autosaves'), (v) => change({autosaves: v}), 'bkpauto'), h('span', {class: 'soft hint'}, t('bk_autosaves_help'))),
    h('div', {class: 'field'}, h('b', {}, t('bk_password')), h('div', {class: 'row'}, h('span', {class: b.hasPassword ? 'good-text' : 'bad-text'}, t(b.hasPassword ? 'bk_password_set' : 'bk_password_none')), button(t(b.hasPassword ? 'change' : 'set'), act(setPassword), b.hasPassword ? 'small' : 'small go', {'data-focus': 'bkpw'})), h('span', {class: 'soft hint'}, t('bk_password_help')))));
}
const toggle = (on, label, set, focus) => h('label', {class: 'switch'}, h('input', {type: 'checkbox', checked: on, 'aria-label': label, 'data-focus': focus, onchange: (e) => set(e.target.checked)}), h('span'));
async function setPassword() {
  const first = passwordField('password', 'password', {minlength: '10', maxlength: '200', required: true, autocomplete: 'new-password'}), again = passwordField('repeat', 'repeat_password', {required: true, autocomplete: 'new-password'});
  const both = [first, again].map((f) => f.querySelector('input'));
  const strong = act(async () => {
    const abc = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789', r = [];
    while (r.length < 24) for (const x of crypto.getRandomValues(new Uint8Array(32))) if (x < 228 && r.length < 24) r.push(abc[x % 57]); // no letter is more likely than another
    both.forEach((i) => { i.value = r.join(''); if (i.type === 'password') i.nextSibling.click(); });
    await copyText(r.join(''));
  });
  const d = await ask({title: t('bk_password'), help: t('bk_password_ask'), ok: t('save'), check: samePasswords, fields: h('div', {class: 'stack', style: {gap: '14px'}}, first, again, h('div', {}, button(t('bk_strong'), strong)))});
  if (!d) return;
  await bk('password', {password: d.password});
  toast(t('password_saved')); await loadBackups(); drawView();
}

/* ---- places ---- */
function address(x) {
  if (x.kind === 'folder') return x.path;
  const port = x.port === S.backups.ports[x.kind] ? '' : ':' + x.port, user = x.user ? x.user + '@' : '';
  if (x.kind === 'smb') return `\\\\${x.host}${port}\\${x.share}${x.path ? '\\' + x.path.replace(/^[/\\]+/, '').replaceAll('/', '\\') : ''}`;
  return `${user}${x.host}${port}${x.path ? (x.path.startsWith('/') ? '' : '/') + x.path : ''}`;
}
function placeTags(x) {
  const tag = (label, c) => h('span', {class: 'tag ' + (c || '')}, t(label)), out = [];
  if (x.kind === 'folder') return [tag('bkt_here', 'warn')];
  if (x.hasPassword) out.push(tag('password'));
  if (x.hasKey) out.push(tag('bkt_key'));
  if (x.kind === 'sftp' || x.kind === 'scp') out.push(x.hostKeyPrint ? tag('bkt_host_ok', 'good') : tag('bkt_host_no', 'bad'));
  if (x.kind === 'ftp') out.push(tag('bkt_plain', 'warn'));
  if (x.kind === 'ftps') out.push(tag({system: 'bkt_tls', ca: 'bkt_tls_ca', pin: 'bkt_tls_pin', none: 'bkt_tls_none'}[x.tlsCheck], x.tlsCheck === 'none' ? 'bad' : 'good'));
  if (x.hasClientKey) out.push(tag('bkt_client'));
  if (x.kind === 'smb') out.push(x.smbEncrypt ? tag('bkt_smb', 'good') : tag('bkt_plain', 'warn'));
  return out;
}
function placeCard(x) {
  const busy = S.backups.job.running, r = x.last;
  return h('div', {class: 'place' + (x.enabled ? '' : ' off')},
    h('div', {class: 'place-head'}, kindIcon(x.kind), h('div', {class: 'grow'}, h('b', {}, x.name), h('div', {class: 'soft hint'}, kindName(x.kind))), toggle(x.enabled, `${t('bk_enabled')}: ${x.name}`, () => bkDo('switch', {id: x.id})(), 'bksw' + x.id)),
    h('div', {class: 'address'}, address(x)), h('div', {class: 'name-tags'}, placeTags(x)),
    !r ? h('div', {class: 'soft hint'}, t('bk_nothing_sent')) : r.error ? h('div', {class: 'bad-text hint'}, `✗ ${when(r.time)}: ${errorText(r)}`) : h('div', {class: 'good-text hint'}, `✓ ${when(r.time)} · ${size(r.size)}`),
    x.kind === 'smb' && !S.backups.smb ? h('div', {class: 'note bad'}, errorText({error: 'bak_tool', detail: 'samba-client'})) : null,
    h('div', {class: 'row'}, button(t('bk_try'), act(() => tryPlace(x)), 'small', {'data-focus': 'bkt' + x.id}), button(t('edit'), () => editor(x), 'small', {'data-focus': 'bke' + x.id}), button(t('bk_there'), act(() => there(x)), 'small', {'data-focus': 'bkl' + x.id, disabled: busy}), h('span', {class: 'grow'}),
      h('button', {class: 'icon', type: 'button', title: t('remove'), 'aria-label': `${t('remove')}: ${x.name}`, 'data-focus': 'bkd' + x.id, onclick: act(async () => { if (await ask({title: t('bk_remove_ask', x.name), help: t('bk_remove_help'), ok: t('remove'), bad: true})) { await bk('delete', {id: x.id}); await loadBackups(); drawView(); } })}, icon('trash'))));
}
const places = () => h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('bk_where')), button(t('bk_add'), act(addPlace), S.backups.targets.length ? 'small' : 'small go', {'data-focus': 'bkadd'})),
  S.backups.targets.length ? h('div', {class: 'places'}, S.backups.targets.map(placeCard)) : h('div', {class: 'empty'}, t('bk_no_places')),
  S.backups.targets.some((x) => x.enabled) && !S.backups.targets.some((x) => x.enabled && x.kind !== 'folder') ? h('div', {class: 'pad'}, h('div', {class: 'note'}, t('bk_only_here'))) : null);
/** A dialog with its own contents. build(close) gives [title, body, foot]. */
function sheet(build) {
  const d = h('dialog', {class: 'editor'});
  const close = () => d.close();
  const draw = () => {
    const top = d.children[1] ? d.children[1].scrollTop : 0, mark = d.contains(document.activeElement) && document.activeElement.dataset.focus;
    const [title, body, foot] = build(close, draw);
    d.setAttribute('aria-label', title);
    d.replaceChildren(h('div', {class: 'editor-head'}, h('h2', {class: 'grow'}, title), h('button', {class: 'icon', type: 'button', title: t('close'), 'aria-label': t('close'), onclick: close}, icon('close'))), h('div', {class: 'editor-body'}, body), foot ? h('div', {class: 'editor-foot'}, foot) : '');
    d.children[1].scrollTop = top;
    const n = mark && d.querySelector(`[data-focus="${CSS.escape(mark)}"]`); if (n) n.focus({preventScroll: true});
  };
  document.body.append(d);
  d.addEventListener('close', () => d.remove());
  draw(); d.showModal();
  return {draw, close, dialog: d};
}
async function addPlace() {
  sheet((close) => [t('bk_add'), h('div', {class: 'kinds'}, Object.keys(KINDS).map((k) => h('button', {type: 'button', onclick: () => { close(); editor({kind: k, name: '', enabled: true, path: k === 'folder' ? S.backups.folder : '', host: '', port: S.backups.ports[k] || 0, user: '', passive: true, tlsCheck: 'system', smbEncrypt: true}); }}, kindIcon(k), h('span', {}, h('b', {}, kindName(k)), h('span', {class: 'soft hint', style: {display: 'block'}}, t('bkk_' + k))))))]);
}
function triedNote(r) {
  if (r.ok) return h('div', {class: 'note', style: {background: 'var(--act-wash)', borderLeftColor: 'var(--good)'}}, h('b', {}, t('bk_try_good')), ' ', t('bk_try_good_help'));
  if (r.hostKey) return null;
  return h('div', {class: 'note bad'}, h('b', {}, t('bk_try_bad')), ' ', errorText(r), r.steps && r.steps.length ? h('div', {class: 'soft hint'}, t('bk_try_steps', r.steps.map((s) => t('bkx_' + s)).join(', '))) : null);
}
async function tryPlace(x) {
  toast(t('working'));
  const r = await bk('try', {id: x.id});
  if (r.ok) { toast(`${x.name}: ${t('bk_try_good')}`); return; }
  editor(x, r); // everything needed to put it right is there
}
/** The editor of one place. The keys belong to a saved place, so their buttons save it first. */
function editor(x, tried) {
  const f = {...x, newPassword: null};
  const send = () => ({...f, port: +f.port || 0, newPassword: f.newPassword || null});
  const take = (v) => { const p = f.newPassword; Object.assign(f, v); f.newPassword = p; };
  const store = async () => { const v = await bk('save', {id: f.id || '', target: send()}); f.newPassword = null; take(v); await loadBackups(); if (S.view === 'backups') drawView(); return v; };
  let result = tried || null;
  const ed = sheet((close, draw) => {
    const ssh = f.kind === 'sftp' || f.kind === 'scp', ftp = f.kind === 'ftp' || f.kind === 'ftps';
    const field = (label, control, help) => h('label', {class: 'field'}, t(label), control, help ? h('span', {class: 'soft hint'}, t(help)) : null);
    const text = (key, props) => h('input', {value: String(f[key] || ''), autocomplete: 'off', spellcheck: 'false', 'data-focus': 'ed' + key, oninput: (e) => { f[key] = e.target.value; }, ...props});
    const check = (key, label) => h('label', {class: 'check-line'}, h('input', {type: 'checkbox', checked: !!f[key], 'data-focus': 'ed' + key, onchange: (e) => { f[key] = e.target.checked; if (key === 'implicit') f.port = f.implicit ? 990 : 21; draw(); }}), h('span', {}, t(label)));
    const part = (title, ...kids) => h('section', {}, h('h3', {}, t(title)), kids);
    const copyable = (value) => h('div', {class: 'copyable'}, h('code', {}, value), copyButton(() => value));
    const doIt = (action, more, before) => act(async () => { let extra = {}; if (before) { extra = await before(); if (!extra) return; } await store(); take(await bk(action, {id: f.id, ...more, ...extra})); await loadBackups(); drawView(); draw(); });
    const attempt = act(async () => { toast(t('working')); result = await bk('try', {id: f.id || '', target: send()}); draw(); ed.dialog.children[1].scrollTop = 0; });
    const trust = act(async () => { await store(); take(await bk('host_trust', {id: f.id, text: result.hostKey})); result = await bk('try', {id: f.id}); await loadBackups(); drawView(); draw(); });
    const ownText = (title, help, withFile) => async () => {
      const area = h('textarea', {name: 'text', required: true, spellcheck: 'false', autocomplete: 'off'});
      const load = async (file) => { const raw = new Uint8Array(await file.arrayBuffer()), s = new TextDecoder().decode(raw); area.value = s.includes('-----BEGIN') ? s : btoa(String.fromCharCode(...raw)); };
      const d = await ask({title: t(title), help: t(help), ok: t('save'), wide: true, fields: h('div', {class: 'stack', style: {gap: '14px'}}, area, h('div', {}, button(t('bk_choose_file'), () => pick(withFile, load))), passwordField('password', 'bk_key_password', {}))});
      return d && {text: d.text, password: d.password};
    };
    const body = [];
    if (result) body.push(triedNote(result) || '');
    if (result && result.hostKey) body.push(h('div', {class: 'note'}, h('b', {}, t('bk_host_new')), h('div', {class: 'file-name', style: {margin: '8px 0'}}, result.hostKey), h('div', {}, t('bk_host_help')), h('div', {class: 'row', style: {marginTop: '10px'}}, button(t('bk_host_trust'), trust, 'go', {'data-focus': 'edtrust'}))));
    if (result && result.pin && !result.ok && ['bak_cert', 'bak_pin'].includes(result.error)) body.push(h('div', {class: 'note'}, h('b', {}, t('bk_cert_seen')), h('div', {}, `${result.cert.subject} · ${t('bk_until', when(result.cert.until))}`), h('div', {class: 'file-name', style: {margin: '8px 0'}}, result.pin), h('div', {}, t('bk_cert_help')), h('div', {class: 'row', style: {marginTop: '10px'}}, button(t('bk_cert_trust'), act(async () => { f.tlsCheck = 'pin'; f.pin = result.pin; result = await bk('try', {id: f.id || '', target: send()}); draw(); }), 'go', {'data-focus': 'edpin'}))));
    if (result && result.error === 'bak_host_key' && f.id) body.push(h('div', {class: 'row'}, button(t('bk_host_forget'), doIt('host_forget'), 'bad', {'data-focus': 'edhostf'})));
    body.push(h('section', {}, h('div', {class: 'fields3'}, field('name', text('name', {maxlength: '80', placeholder: kindName(f.kind)})), h('div', {class: 'field'}, t('bk_enabled'), toggle(f.enabled, t('bk_enabled'), (v) => { f.enabled = v; }, 'eden')))));
    if (f.kind === 'folder') body.push(part('bk_place', field('bf_path', text('path', {placeholder: S.backups.folder}), 'bk_folder_help'), h('div', {class: 'note'}, t('bk_folder_warn'))));
    else {
      body.push(part('bk_place', h('div', {class: 'fields3'}, field('bf_host', text('host', {placeholder: 'backup.example.net', autocapitalize: 'none'})), field('bf_port', text('port', {type: 'number', min: 1, max: 65535})),
        f.kind === 'smb' ? field('bf_share', text('share')) : null, field('bf_path', text('path'), f.kind === 'smb' ? 'bk_path_smb' : 'bk_path_help')),
        ftp ? check('passive', 'bk_passive') : null, f.kind === 'ftps' ? check('implicit', 'bk_implicit') : null, f.kind === 'smb' ? check('smbEncrypt', 'bk_smb_encrypt') : null, f.kind === 'ftp' ? h('div', {class: 'note'}, t('bk_ftp_warn')) : null));
      const pw = passwordField('newPassword', 'password', {'data-focus': 'edpw', autocomplete: 'new-password', value: f.newPassword || '', placeholder: t(f.hasPassword ? 'bk_password_keep' : 'not_set'), oninput: (e) => { f.newPassword = e.target.value; }});
      body.push(part('bk_login', ssh ? h('div', {class: 'soft'}, t('bk_login_ssh')) : null, h('div', {class: 'fields3'}, field('bf_user', text('user', {autocapitalize: 'none'})), pw, f.kind === 'smb' ? field('bf_domain', text('domain'), 'bk_domain_help') : null)));
    }
    if (ssh) {
      body.push(part('bk_ssh_key', h('div', {class: 'soft'}, t('bk_ssh_key_help')), h('div', {class: 'row'}, button(t('bk_key_new'), doIt('key_new', {}, async () => !f.hasKey || await ask({title: t('bk_key_new_ask'), help: t('bk_key_new_help'), ok: t('bk_key_new')})), f.hasKey ? '' : 'go', {'data-focus': 'edknew'}), button(t('bk_key_own'), doIt('key_own', {}, ownText('bk_key_own', 'bk_key_own_help', ''))),
        f.hasKey ? button(t('download'), act(async () => save('OpenTTDAdmin-backup.key', (await bk('key_get', {id: f.id})).text))) : null, f.hasKey ? button(t('bk_forget'), doIt('key_forget'), 'bad') : null),
        f.pub ? [h('div', {class: 'soft hint'}, t('bk_pub')), copyable(f.pub), h('div', {class: 'soft hint'}, t('bk_pub_command', f.user)), copyable(`mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${f.pub}' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`)] : null,
        f.hasKey ? h('details', {}, h('summary', {class: 'soft'}, t('bf_sshCert')), h('textarea', {'aria-label': t('bf_sshCert'), spellcheck: 'false', placeholder: 'ssh-ed25519-cert-v01@openssh.com AAAA…', value: f.sshCert || '', oninput: (e) => { f.sshCert = e.target.value; }})) : null));
      body.push(part('bk_host_key', h('div', {class: 'soft'}, t('bk_host_key_help')), f.hostKeyPrint ? [copyable(f.hostKeyPrint), h('div', {class: 'row'}, h('span', {class: 'good-text grow'}, t('bkt_host_ok')), button(t('bk_forget'), doIt('host_forget'), 'bad'))] : h('div', {class: 'warn-text'}, t('bk_host_none'))));
    }
    if (f.kind === 'ftps') {
      body.push(part('bk_tls', field('bk_tls_check', h('select', {'data-focus': 'edtls', onchange: (e) => { f.tlsCheck = e.target.value; draw(); }}, ['system', 'ca', 'pin', 'none'].map((v) => h('option', {value: v, selected: f.tlsCheck === v}, t('bk_tls_' + v))))),
        f.tlsCheck === 'ca' ? field('bf_ca', h('textarea', {spellcheck: 'false', placeholder: '-----BEGIN CERTIFICATE-----', value: f.ca || '', oninput: (e) => { f.ca = e.target.value; }})) : null, f.tlsCheck === 'pin' ? field('bf_pin', text('pin'), 'bk_pin_help') : null, f.tlsCheck === 'none' ? h('div', {class: 'note bad'}, t('bk_tls_none_warn')) : null));
      body.push(part('bk_client_cert', h('div', {class: 'soft'}, t('bk_client_help')), h('div', {class: 'row'}, button(t('bk_cert_new'), doIt('cert_new')), button(t('bk_cert_own'), doIt('cert_own', {}, ownText('bk_cert_own', 'bk_cert_own_help', '.pem,.crt,.pfx,.p12'))), f.hasClientKey ? button(t('download'), () => save('OpenTTDAdmin-backup.crt', f.clientCert)) : null, f.hasClientKey ? button(t('bk_forget'), doIt('cert_forget'), 'bad') : null),
        f.clientCertInfo ? h('div', {class: 'good-text'}, `${f.clientCertInfo.subject} · ${t('bk_until', when(f.clientCertInfo.until))}`) : null));
    }
    return [f.name || kindName(f.kind), body, [button(t('close'), close), button(t('bk_try'), attempt, '', {'data-focus': 'edtry'}), button(t('save'), act(async () => { await store(); toast(t('saved')); close(); }), 'go', {'data-focus': 'edsave'})]];
  });
}
async function there(x) {
  toast(t('working'));
  let list = await bk('list', {id: x.id});
  sheet((close, draw) => [t('bk_there_at', x.name), list.length ? h('div', {class: 'table runs'}, h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, t('file')), h('th', {}, t('time')), h('th', {class: 'num'}, t('size')), h('th', {}, h('span', {class: 'sr'}, t('action'))))), h('tbody', {}, list.map((b) => h('tr', {}, h('td', {}, h('span', {class: 'file-name'}, b.name), b.mine ? null : h('span', {class: 'tag warn'}, t('bk_other_server', b.host))), h('td', {class: 'nowrap'}, when(b.time)), h('td', {class: 'num nowrap'}, size(b.size)),
    h('td', {}, h('div', {class: 'row', style: {flexWrap: 'nowrap'}}, button(t('download'), act(async () => { close(); download(await job('fetch', {id: x.id, name: b.name})); }), 'small'), button(t('bk_check_one'), act(async () => { close(); await job('check', {id: x.id, name: b.name}); }), 'small'), button(t('bk_restore'), act(async () => { close(); const j = await job('fetch', {id: x.id, name: b.name}); if (j.ok) await restore(j.token); }), 'small'),
      h('button', {class: 'icon', type: 'button', title: t('delete'), 'aria-label': `${t('delete')}: ${b.name}`, onclick: act(async () => { if (await ask({title: t('delete_ask', b.name), help: t('delete_help'), ok: t('delete'), bad: true})) { await bk('remove', {id: x.id, name: b.name}); list = list.filter((o) => o !== b); draw(); } })}, icon('trash'))))))))) : h('div', {class: 'empty'}, t('bk_none_there'))]);
}

/* ---- restore ---- */
async function fromFile() {
  pick('.enc', async (file) => {
    toast(t('bk_uploading'));
    const r = await api('backups/upload', undefined, {method: 'POST', headers: {'Content-Type': 'application/octet-stream'}, body: file});
    await restore(r.token);
  });
}
async function restore(token) {
  let password = '', info = null;
  while (!info) {
    try { info = await bk('look', {token, password}); } catch (e) {
      if (e.code !== 'bak_wrong_password') throw e;
      const d = await ask({title: t('bk_password'), help: t(password ? 'e_bak_wrong_password' : 'bk_password_other'), ok: t('ok'), fields: passwordField('password', 'password', {required: true})});
      if (!d) return;
      password = d.password;
    }
  }
  const fact = (label, value) => [h('dt', {}, t(label)), h('dd', {}, value)];
  const line = (name, label, help) => h('label', {class: 'check-line'}, h('input', {type: 'checkbox', name, value: '1', checked: true}), h('span', {}, h('b', {}, t(label)), h('span', {class: 'soft hint', style: {display: 'block'}}, t(help))));
  const d = await ask({title: t('bk_restore_ask'), ok: t('bk_restore'), bad: true, wide: true, check: (v) => (v.app || v.game ? null : t('bk_restore_nothing')), fields: h('div', {class: 'stack', style: {gap: '16px'}},
    h('dl', {class: 'facts'}, fact('bk_made', `${when(info.made)} · ${info.host}`), fact('bk_versions', `OpenTTDAdmin ${info.version} · OpenTTD ${info.openttd}`), fact('bk_game', info.game ? `${info.game.server} · ${gameDate(info.game.date)}` : t(info.save ? 'bk_game_saved' : 'bk_game_none')), fact('bk_admins', num(info.admins))),
    line('app', 'bk_restore_app', 'bk_restore_app_help'), line('game', 'bk_restore_game', 'bk_restore_game_help'), h('div', {class: 'note'}, t('bk_restore_help', S.backups.before)))});
  if (!d) return;
  await job('restore', {token, password, app: !!d.app, game: !!d.game});
}
async function guide() {
  const g = await bk('guide');
  sheet((close) => [t('bk_guide'), h('pre', {class: 'guide', lang: 'en', tabindex: '0'}, g.text), [button(t('close'), close), copyButton(() => g.text), button(t('download'), () => save(g.name, g.text), 'go')]]);
}
function sent() {
  const b = S.backups;
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('bk_sent')), b.runs.length ? button(t('bk_clear'), bkDo('forget', {name: 'runs'}), 'small', {'data-focus': 'bkcr'}) : null),
    b.runs.length ? h('div', {class: 'table runs'}, h('table', {}, h('thead', {}, h('tr', {}, ['time', 'file', 'size', 'bk_reached', 'who'].map((k) => h('th', {class: k === 'size' ? 'num' : null}, t(k))), h('th', {}, h('span', {class: 'sr'}, t('action'))))), h('tbody', {}, b.runs.map((r) => h('tr', {},
      h('td', {class: 'nowrap'}, when(r.time)), h('td', {}, r.file ? h('span', {class: 'file-name'}, r.file) : null, r.game ? h('div', {class: 'soft hint'}, t('bk_game_date', gameDate(r.game))) : null, r.error ? h('div', {class: 'bad-text'}, errorText(r)) : null), h('td', {class: 'num nowrap'}, r.size ? size(r.size) : '–'),
      h('td', {}, h('div', {class: 'name-tags'}, (r.targets || []).map((x) => h('span', {class: 'tag ' + (x.error ? 'bad' : 'good')}, `${x.error ? '✗' : '✓'} ${x.name}`))), (r.targets || []).filter((x) => x.error || x.old).map((x) => h('div', {class: 'hint ' + (x.error ? 'bad-text' : 'warn-text')}, `${x.name}: ${x.error ? errorText(x) : t('bk_old_stay', x.old)}`))),
      h('td', {}, r.by === 'plan' ? t('bk_plan') : r.by), h('td', {class: 'num'}, h('button', {class: 'icon', type: 'button', title: t('remove'), 'aria-label': t('remove'), 'data-focus': 'bkr' + r.id, onclick: bkDo('forget', {name: 'runs', entry: r.id})}, icon('close')))))))) : h('div', {class: 'empty'}, t('nothing_yet')));
}
PAGES.backups = () => {
  if (!S.backups) return [header(t('backups')), h('div', {class: 'empty'}, t('working'))];
  return [header(t('backups')), h('div', {class: 'stack'}, h('div', {class: 'soft', style: {maxWidth: '90ch'}}, t('bk_about')), hero(), planSheet(), places(), trials(), sent())];
};
