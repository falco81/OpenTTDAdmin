'use strict';
/* ---- updates of OpenTTDAdmin ---- */
const UPDATE_STEPS = [['start', 'upd_start'], ['download', 'upd_download'], ['verify', 'upd_verify'], ['install', 'upd_install_step']];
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
    try { S.update = await api('update'); } catch (e) { /* the service is restarting */ }
    if (!S.me) return;
    if (S.update.version !== S.me.version) { location.reload(); return; }
    if (S.view === 'updates') drawView();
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
function updateJob(j) {
  if (!j) return null;
  if (updateRunning()) return h('div', {class: 'pad stack', role: 'status', style: {gap: '8px'}}, h('b', {}, t('upd_running', j.version)), h('ol', {class: 'steps'}, UPDATE_STEPS.map(([s, label]) => h('li', {'data-on': s === j.state ? '1' : null}, t(label)))));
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
