'use strict';
/* ---- updates of OpenTTDAdmin ---- */
const UPDATE_STEPS = [['start', 'upd_start'], ['download', 'upd_download'], ['verify', 'upd_verify'], ['install', 'upd_install_step'], ['restart', 'upd_restart']];
const updateRunning = () => !!(S.update && S.update.job && UPDATE_STEPS.some(([s]) => s === S.update.job.state));
let updateTimer = null;
async function loadUpdate() {
  S.update = await api('update');
  if (S.drafts.updateUrl === undefined) S.drafts.updateUrl = S.update.url;
  watchUpdate();
}
/** Follows a running update. The web service restarts meanwhile, so missing answers are expected. */
function watchUpdate() {
  clearTimeout(updateTimer);
  if (!updateRunning()) return;
  updateTimer = setTimeout(async () => {
    const before = S.update.job.state;
    try { S.update = await api('update'); } catch (e) { if (before === 'install') S.update.job.state = 'restart'; }
    if (!S.me) return;
    if (S.update.version !== S.me.version) { location.reload(); return; }
    if (S.view === 'updates' && S.update.job && S.update.job.state !== before) drawView();
    watchUpdate();
  }, 1500);
}
async function saveUpdateUrl(url) {
  await api('update', {action: 'url', url});
  S.releases = null; delete S.drafts.updateUrl;
  toast(t('upd_url_saved')); await loadView();
}
async function installUpdate(version) {
  if (!await ask({title: t('upd_ask', version), help: t('upd_ask_help'), ok: t('upd_install', version)})) return;
  await api('update', {action: 'install', version});
  await loadView();
}
/** The stages of a running update: finished ones are ticked, the current one turns. */
function updateSteps(j) {
  const at = UPDATE_STEPS.findIndex(([s]) => s === j.state);
  return h('div', {class: 'pad progress'},
    h('div', {class: 'row', role: 'status'}, h('b', {class: 'grow'}, t('upd_running', j.version)), h('span', {class: 'soft'}, t('upd_step', at + 1, UPDATE_STEPS.length, t(UPDATE_STEPS[at][1])))),
    h('ol', {class: 'steps'}, UPDATE_STEPS.map(([, label], i) => h('li', {class: i < at ? 'done' : i === at ? 'now' : null, 'aria-current': i === at ? 'step' : null}, h('span', {class: 'dot', 'aria-hidden': 'true'}, i < at ? icon('check') : String(i + 1)), h('span', {}, t(label))))),
    h('div', {class: 'soft hint'}, t('upd_wait')));
}
function updateJob(j) {
  if (!j) return null;
  if (updateRunning()) return updateSteps(j);
  if (j.state === 'done') return h('div', {class: 'pad soft'}, `${t('upd_done', j.version)} · ${when(j.time)}`);
  const log = j.error === 'update_install', tail = h('pre', {class: 'log-tail', tabindex: '0'}, j.detail);
  setTimeout(() => { tail.scrollTop = tail.scrollHeight; });
  return h('div', {class: 'pad'}, h('div', {class: 'note bad'}, h('b', {}, `${t('upd_failed', j.version)} · ${when(j.time)}`), h('div', {}, errorText({error: j.error, detail: log ? '' : j.detail})), log && j.detail ? tail : null));
}
PAGES.updates = () => {
  const u = S.update, busy = updateRunning();
  if (!u) return [header(t('updates')), h('div', {class: 'empty'}, t('working'))];
  const check = act(async () => { S.releases = (await api('update', {action: 'check'})).releases; drawView(); });
  const form = h('form', {class: 'pad stack', style: {gap: '12px'}, onsubmit: act(() => saveUpdateUrl(S.drafts.updateUrl))},
    h('label', {class: 'field'}, t('upd_url'), draft('updateUrl', {type: 'url', required: true, pattern: 'https://.+', maxlength: '500', spellcheck: 'false', autocomplete: 'off', 'data-focus': 'updateUrl'})),
    h('div', {class: 'soft'}, t('upd_url_help')),
    h('div', {class: 'row'}, h('button', {class: 'btn go', disabled: busy}, t('save')), u.url === u.default ? null : button(t('upd_default'), act(() => saveUpdateUrl(u.default)), '', {disabled: busy})));
  const list = S.releases;
  return [header(t('updates'), button(t('upd_check'), check, 'go', {disabled: busy, 'data-focus': 'updateCheck'})),
    h('div', {class: 'stack'},
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('span', {class: 'grow'}, t('upd_installed')), h('b', {}, u.version)), updateJob(u.job),
        busy || (list && list.length) ? null : h('div', {class: 'pad'}, t(list ? 'upd_none' : 'upd_unknown'))),
      list && list.length && !busy ? h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('upd_available'))), list.map((r, i) => h('div', {class: 'pad stack', style: {gap: '10px', borderTop: i ? '1px solid var(--line)' : null}},
        h('div', {class: 'row'}, h('b', {}, r.version), h('span', {class: 'soft grow'}, `${new Date(r.date).toLocaleDateString(locale(), {dateStyle: 'medium'})} · ${bytes(r.size)}`), button(t('upd_install', r.version), act(() => installUpdate(r.version)), i ? '' : 'go')),
        h('div', {class: 'notes', lang: 'en'}, r.notes)))) : null,
      h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('upd_source'))), form))];
};
