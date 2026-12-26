'use strict';
/* ---- start ---- */
async function start() {
  S.me = await api('me');
  LANG = S.me.lang; document.documentElement.lang = LANG;
  $('app').replaceChildren(); topKey = '';
  const v = location.hash.slice(1); S.view = VIEWS.includes(v) ? v : 'overview';
  draw(); openSocket();
  loadView().catch(report);
}
window.addEventListener('popstate', () => { const v = location.hash.slice(1); if (S.me && VIEWS.includes(v) && (S.over || v !== S.view)) { S.over = false; go(v); } });
setInterval(() => { if (S.me && S.view === 'overview' && !document.hidden && !S.busy) api('service').then((s) => { S.service = s; refreshView(); }).catch(() => {}); }, 15000);
(async () => {
  try { LANG = localStorage.getItem('lang') || (navigator.language.startsWith('cs') ? 'cs' : 'en'); } catch (e) { /* optional */ }
  document.documentElement.lang = LANG;
  try { await start(); } catch (e) { S.me = null; draw(); }
})();
