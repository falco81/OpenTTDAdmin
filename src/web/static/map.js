'use strict';
/* The map: pictures drawn by the game itself, with names on top. */

const M = {meta: null, info: null, scale: 0, x: 0, y: 0, tiles: new Map(), busy: 0, step: '', failure: '', names: true, stations: true, mark: null, corner: null, hover: null, goal: null, page: null};
const TILE_W = 32, TILE_H = 16, HEIGHT = 8;
/** Pixel of the northern corner of a tile. */
const tilePixel = (x, y, z) => [(y - x) * TILE_W + M.info.originX, (x + y) * TILE_H + M.info.originY - (z || 0) * HEIGHT];
/** The tile at a pixel, if the land there had the given height. */
function pixelTile(px, py, z) { const a = (px - M.info.originX) / TILE_W, b = (py - M.info.originY + (z || 0) * HEIGHT) / TILE_H; return [Math.floor((b - a) / 2), Math.floor((a + b) / 2)]; }

function showOnMap(x, y) { M.goal = [x, y]; if (S.view === 'map') M.page.goal(); else go('map'); }
let changeTimer = null;
/** The land was changed: draw a new map shortly after the last change. */
function mapChanged() {
  if (S.view !== 'map') { M.stale = true; return; }
  clearTimeout(changeTimer);
  changeTimer = setTimeout(() => { api('map', {}).then(() => M.page && M.page.poll()).catch(() => {}); }, 1500);
}

function mapItems(d) {
  const at = {x: d.x, y: d.y}, items = [d.what || t('tile', d.x, d.y)];
  const owners = (d.owners || []).filter(companyById);
  items.push([t('live_show'), () => liveShow(d.x, d.y)], [t('copy_place'), () => copyText(`${d.x} ${d.y}`)]);
  if (d.station) items.push([t('rename_station'), async () => { if (!needEditing()) return; const o = (await api('world?list=stations')).find((s) => s.n === d.station); if (o) await askText('station_name', o.i, t('rename_title', o.n), o.n); }]);
  owners.forEach((id) => items.push([t('open_company', companyName(id)), () => pickCompany(id)]));
  if (d.town) items.push([t('town_more', d.town), async (ev) => { if (!needEditing()) return; const o = (await api('world?list=towns')).find((x) => x.n === d.town); if (o) popup(ev, townItems(o)); }]);
  items.push(null);
  if (M.corner) {
    const c = M.corner, area = {x: Math.min(c.x, d.x), y: Math.min(c.y, d.y), x2: Math.max(c.x, d.x), y2: Math.max(c.y, d.y)}, w = area.x2 - area.x + 1, l = area.y2 - area.y + 1, big = w > 64 || l > 64;
    const end = (fn) => async () => { M.corner = null; if (M.page) M.page.paint(); await fn(); };
    items.push(t(big ? 'area_too_big' : 'area_size', w, l),
      [t('area_level'), end(() => change('level', {x: c.x, y: c.y, x2: d.x, y2: d.y})), '', big], [t('area_trees'), end(() => change('trees', area)), '', big],
      [t('area_clear'), async () => { if (await ask({title: t('clear_ask'), help: t('clear_help'), ok: t('area_clear'), bad: true})) await end(() => change('clear', area))(); }, 'bad', big], [t('area_cancel'), end(async () => {})]);
  } else {
    items.push([t('raise'), () => change('raise', at)], [t('lower'), () => change('lower', at)], [t('plant'), () => change('trees', {x: Math.max(1, d.x - 1), y: Math.max(1, d.y - 1), x2: d.x + 1, y2: d.y + 1})],
      [t('clear'), async () => { if (await ask({title: t('clear_ask'), help: t('clear_help'), ok: t('clear'), bad: true})) await change('clear', {...at, x2: d.x, y2: d.y}); }, 'bad'],
      [t('area_start'), () => { M.corner = {x: d.x, y: d.y, z: d.height}; toast(t('area_hint')); if (M.page) M.page.paint(); }]);
  }
  items.push(null,
    [t('found_town'), async () => { const r = await ask({title: t('found_town'), ok: t('found'), fields: [h('label', {class: 'field'}, t('town_name'), h('input', {name: 'value', maxlength: '30', placeholder: t('random_name')})), h('label', {class: 'field'}, t('size'), h('select', {name: 'size'}, [0, 1, 2].map((i) => h('option', {value: String(i), selected: i === 1}, t('town_size_' + i))))), h('label', {class: 'row'}, h('input', {type: 'checkbox', name: 'city'}), t('is_city'))]}); if (r) await change('town_found', {...at, value: r.value, size: +r.size, city: !!r.city}); }],
    [t('build_industry'), async () => { if (!needEditing()) return; const list = (await api('world?list=industry_types')).sort((a, b) => a.n.localeCompare(b.n, locale())); const r = await ask({title: t('build_industry'), ok: t('build'), fields: h('label', {class: 'field'}, t('kind'), h('select', {name: 'item'}, list.map((x) => h('option', {value: String(x.i)}, x.n))))}); if (r) await change('industry_build', {...at, item: +r.item}); }],
    [t('place_sign'), async () => { const r = await ask({title: t('place_sign'), ok: t('save'), fields: textField('', 30, 'sign_text')}); if (r) await change('sign_add', {...at, value: r.value}); }]);
  return items;
}

PAGES.map = () => {
  const cv = h('canvas', {tabindex: '0', 'aria-label': t('map')}), info = h('div', {class: 'coords', hidden: true}), label = h('span', {class: 'soft'}), wait = h('div', {class: 'gate', hidden: true});
  const box = h('div', {class: 'map'}, cv, wait, info, h('div', {class: 'zoom'}, h('button', {type: 'button', 'aria-label': t('zoom_in'), title: t('zoom_in'), onclick: () => zoomTo(1)}, '+'), h('button', {type: 'button', 'aria-label': t('zoom_out'), title: t('zoom_out'), onclick: () => zoomTo(-1)}, '−')));
  const ctx = cv.getContext('2d', {alpha: false});
  let dead = false, asked = 0, anim = null, timer = null;
  const fit = () => Math.min(cv.width / M.meta.width, cv.height / M.meta.height);
  const world = ([px, py]) => [M.x + (px - cv.width / 2) / M.scale, M.y + (py - cv.height / 2) / M.scale];
  const screen = (wx, wy) => [cv.width / 2 + (wx - M.x) * M.scale, cv.height / 2 + (wy - M.y) * M.scale];
  const point = (e) => { const r = cv.getBoundingClientRect(), k = cv.width / r.width; return [(e.clientX - r.left) * k, (e.clientY - r.top) * k]; };
  const paint = () => { if (!asked && !dead) asked = requestAnimationFrame(() => { asked = 0; render(); }); };

  const want = [];
  const fetchNext = () => {
    while (M.busy < 6 && want.length) {
      const [key, level, x, y] = want.shift(), id = M.meta.id, img = new Image();
      M.busy++;
      const entry = M.tiles.get(key) || {}; entry.loading = id; M.tiles.set(key, entry);
      const done = (ok) => { M.busy--; if (entry.loading === id) entry.loading = null; if (ok) { entry.img = img; entry.id = id; } else { entry.failed = Date.now(); if (M.page && !M.step) { M.step = 'saving'; M.page.poll(); } } if (M.page) { M.page.paint(); } };
      img.onload = () => done(true); img.onerror = () => done(false);
      img.src = `api/map/${id}/${level}/${x}/${y}`;
    }
  };
  function render() {
    if (dead || !M.meta || !cv.width) return;
    const {width, height, levels, size, id} = M.meta;
    if (!M.scale) { M.scale = fit(); M.x = width / 2; M.y = height / 2; }
    M.scale = Math.max(Math.min(fit(), 1), Math.min(4, M.scale));
    M.x = Math.max(0, Math.min(width, M.x)); M.y = Math.max(0, Math.min(height, M.y));
    ctx.setTransform(1, 0, 0, 1, 0, 0); ctx.fillStyle = '#000'; ctx.fillRect(0, 0, cv.width, cv.height);
    const level = Math.max(0, Math.min(levels - 1, Math.floor(Math.log2(1 / M.scale) + 0.01)));
    const exact = Math.abs(M.scale * 2 ** level - 1) < 1e-6 || M.scale > 1;
    ctx.imageSmoothingEnabled = !exact; ctx.imageSmoothingQuality = 'high';
    const span = size * 2 ** level, [x0, y0] = world([0, 0]), [x1, y1] = world([cv.width, cv.height]);
    const cx = Math.floor(M.x / span), cy = Math.floor(M.y / span), list = [];
    for (let y = Math.max(0, Math.floor(y0 / span)); y * span < Math.min(height, y1); y++) for (let x = Math.max(0, Math.floor(x0 / span)); x * span < Math.min(width, x1); x++) list.push([x, y]);
    list.sort((a, b) => Math.hypot(a[0] - cx, a[1] - cy) - Math.hypot(b[0] - cx, b[1] - cy));
    want.length = 0;
    for (const [x, y] of list) {
      const key = `${level}/${x}/${y}`, e = M.tiles.get(key);
      const [ax, ay] = screen(x * span, y * span).map(Math.round), [bx, by] = screen((x + 1) * span, (y + 1) * span).map(Math.round);
      if (e) { M.tiles.delete(key); M.tiles.set(key, e); } // keeps the most recently used last
      if (e && e.img) ctx.drawImage(e.img, ax, ay, bx - ax, by - ay);
      else for (let l = level + 1; l < levels; l++) { // meanwhile show a part of a coarser picture
        const n = 2 ** (l - level), p = M.tiles.get(`${l}/${Math.floor(x / n)}/${Math.floor(y / n)}`);
        if (p && p.img) { const s = size / n; ctx.imageSmoothingEnabled = true; ctx.drawImage(p.img, (x % n) * s, (y % n) * s, s, s, ax, ay, bx - ax, by - ay); ctx.imageSmoothingEnabled = !exact; break; }
      }
      if ((!e || e.id !== id) && !(e && (e.loading === id || Date.now() - (e.failed || 0) < 5000))) want.push([key, level, x, y]);
    }
    fetchNext();
    if (M.tiles.size > 500) for (const [k, e] of M.tiles) { if (M.tiles.size <= 400) break; if (!e.loading && +k.split('/')[0] < levels - 3) M.tiles.delete(k); }
    if (M.info) { drawMarks(); drawNames(); }
  }
  const diamond = (x, y, x2, y2, z) => { const p = [tilePixel(x, y, z), tilePixel(x, y2 + 1, z), tilePixel(x2 + 1, y2 + 1, z), tilePixel(x2 + 1, y, z)].map((q) => screen(...q)); ctx.beginPath(); p.forEach((q, i) => (i ? ctx.lineTo(...q) : ctx.moveTo(...q))); ctx.closePath(); };
  function drawMarks() {
    ctx.lineWidth = 2 * (devicePixelRatio || 1);
    if (M.corner) { const c = M.corner, o = M.hover ? pixelTile(...M.hover, c.z) : [c.x, c.y]; diamond(Math.min(c.x, o[0]), Math.min(c.y, o[1]), Math.max(c.x, o[0]), Math.max(c.y, o[1]), c.z); ctx.fillStyle = 'rgb(240 180 41/.28)'; ctx.fill(); ctx.strokeStyle = '#f0b429'; ctx.stroke(); }
    if (M.mark) { diamond(M.mark.x, M.mark.y, M.mark.x, M.mark.y, M.mark.height); ctx.strokeStyle = '#fff'; ctx.stroke(); }
  }
  function drawNames() {
    const k = devicePixelRatio || 1, taken = [], [x0, y0] = world([0, 0]), [x1, y1] = world([cv.width, cv.height]), inside = ([x, y]) => x > x0 && x < x1 && y > y0 && y < y1;
    const place = (text, at, px, dy, draw) => {
      ctx.font = `${px * k}px "OpenTTD Sans",sans-serif`;
      const w = ctx.measureText(text).width + 8 * k, hh = (px + 6) * k, [sx, sy] = screen(...at), b = [Math.round(sx - w / 2), Math.round(sy + dy * k - hh / 2), w, hh];
      if (taken.some((o) => b[0] < o[0] + o[2] && o[0] < b[0] + b[2] && b[1] < o[1] + o[3] && o[1] < b[1] + b[3])) return;
      taken.push(b); draw(b, px * k);
    };
    ctx.textBaseline = 'middle'; ctx.textAlign = 'left';
    if (M.names) for (const o of M.info.towns) if (inside(o.at)) { const big = o.p > 20000 ? 17 : o.p > 3000 ? 15 : 13; if (taken.length > 220) break; place(M.scale >= 0.25 ? `${o.n} (${num(o.p)})` : o.n, o.at, big, 0, (b) => { const x = b[0] + 4 * k, y = b[1] + b[3] / 2; ctx.fillStyle = '#000'; ctx.fillText(o.n === '' ? '' : M.scale >= 0.25 ? `${o.n} (${num(o.p)})` : o.n, x + k, y + k); ctx.fillText(M.scale >= 0.25 ? `${o.n} (${num(o.p)})` : o.n, x + k, y); ctx.fillStyle = '#fff'; ctx.fillText(M.scale >= 0.25 ? `${o.n} (${num(o.p)})` : o.n, x, y); }); }
    if (M.stations && M.scale >= 0.124) for (const o of M.info.stations) if (inside(o.at)) place(o.n, o.at, 12, 24, (b) => { const c = companyById(o.o); ctx.fillStyle = c ? LIVERY[c.colour] : '#777'; ctx.fillRect(...b); ctx.strokeStyle = 'rgb(0 0 0/.6)'; ctx.lineWidth = k; ctx.strokeRect(...b); ctx.fillStyle = c && [3, 5, 9, 12, 14, 15].includes(c.colour) ? '#111' : '#fff'; ctx.fillText(o.n, b[0] + 4 * k, b[1] + b[3] / 2 + k); });
  }
  /** Zoom like the game: every step doubles or halves the size, so pixels stay sharp. */
  function zoomTo(dir, at) {
    if (!M.meta) return;
    at = at || [cv.width / 2, cv.height / 2];
    const from = anim ? anim.to : M.scale, step = Math.log2(from), next = dir > 0 ? Math.floor(step + 1.001) : Math.ceil(step - 1.001);
    const to = Math.max(Math.min(fit(), 1), Math.min(4, 2 ** next)), [wx, wy] = world(at), start = M.scale, t0 = performance.now(), len = matchMedia('(prefers-reduced-motion:reduce)').matches ? 1 : 140;
    const run = anim = {to};
    const frame = (now) => { if (dead || anim !== run) return; const f = Math.min(1, Math.max(0, (now - t0) / len)); M.scale = f === 1 ? to : start * (to / start) ** f; M.x = wx - (at[0] - cv.width / 2) / M.scale; M.y = wy - (at[1] - cv.height / 2) / M.scale; paint(); if (f < 1) requestAnimationFrame(frame); else anim = null; };
    requestAnimationFrame(frame);
  }
  const query = async (e) => { const [x, y] = world(point(e)).map(Math.round); return M.meta ? api(`map/${M.meta.id}/tile?x=${x}&y=${y}`) : {}; };
  const showInfo = (d) => {
    M.mark = d.what ? d : null; info.hidden = !d.what;
    if (d.what) info.replaceChildren(h('b', {}, d.what), ...[d.station && [t('station'), d.station], ...(d.owners || []).map((id) => [t('owner'), companyName(id)]), d.town && [t('town'), d.town], [t('place'), `${d.x} × ${d.y}, ${t('height')} ${d.height}`]].filter(Boolean).map(([k, v]) => h('div', {}, k + ': ' + v)));
    paint();
  };
  const ptr = new Map(); let gap = 0, moved = 0, turn = 0;
  cv.addEventListener('pointerdown', (e) => { if (e.button === 2) return; cv.setPointerCapture(e.pointerId); if (!ptr.size) moved = 0; ptr.set(e.pointerId, point(e)); box.classList.add('drag'); });
  cv.addEventListener('pointermove', (e) => {
    const p = point(e), old = ptr.get(e.pointerId);
    if (old && ptr.size === 1 && M.scale) { moved += Math.abs(p[0] - old[0]) + Math.abs(p[1] - old[1]); anim = null; M.x -= (p[0] - old[0]) / M.scale; M.y -= (p[1] - old[1]) / M.scale; paint(); }
    if (old) ptr.set(e.pointerId, p);
    if (ptr.size === 2) { moved = 99; const [a, b] = [...ptr.values()], d = Math.hypot(a[0] - b[0], a[1] - b[1]), mid = [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2]; if (gap && M.scale) { const [wx, wy] = world(mid); M.scale = Math.max(Math.min(fit(), 1), Math.min(4, M.scale * d / gap)); M.x = wx - (mid[0] - cv.width / 2) / M.scale; M.y = wy - (mid[1] - cv.height / 2) / M.scale; paint(); } gap = d; }
    if (M.corner && M.scale) { M.hover = world(p); paint(); }
  });
  const up = (e) => { const had = ptr.delete(e.pointerId); gap = 0; if (ptr.size) return; box.classList.remove('drag'); if (had && e.type === 'pointerup' && moved < 6) query(e).then(showInfo).catch(() => {}); };
  cv.addEventListener('pointerup', up); cv.addEventListener('pointercancel', up);
  cv.addEventListener('wheel', (e) => { e.preventDefault(); turn += e.deltaY * (e.deltaMode ? 40 : 1); if (Math.abs(turn) < 60) return; const dir = turn < 0 ? 1 : -1; turn = 0; zoomTo(dir, point(e)); }, {passive: false});
  cv.addEventListener('contextmenu', async (e) => { e.preventDefault(); const at = {clientX: e.clientX, clientY: e.clientY}; ptr.clear(); box.classList.remove('drag'); try { const d = await query(e); if (!d.what) return; showInfo(d); popup(at, mapItems(d)); } catch (x) { report(x); } });
  cv.addEventListener('keydown', (e) => {
    const s = 120 / (M.scale || 1), k = {ArrowLeft: [-s, 0], ArrowRight: [s, 0], ArrowUp: [0, -s], ArrowDown: [0, s]}[e.key];
    if (k) { e.preventDefault(); M.x += k[0]; M.y += k[1]; paint(); } else if (e.key === '+' || e.key === '=') zoomTo(1); else if (e.key === '-') zoomTo(-1); else if (e.key === 'Escape' && M.corner) { M.corner = null; paint(); }
  });
  const showStep = () => {
    const say = M.step ? t('map_' + M.step) : M.failure ? t('map_failed') + ' ' + M.failure : '';
    label.textContent = M.meta ? (M.step ? say : t('map_time', clock(M.meta.time)) + (M.failure ? '. ' + say : '. ' + t('map_hint'))) : '';
    wait.hidden = !!M.meta; if (!M.meta) wait.replaceChildren(h('h1', {}, say || t('map_loading')), h('p', {}, M.failure ? '' : t('map_first')));
  };
  const goal = () => { if (!M.goal || !M.info) return; const [x, y] = M.goal; M.goal = null; anim = null; const p = tilePixel(x, y); M.x = p[0]; M.y = p[1] + 16; M.scale = 1; query({clientX: cv.getBoundingClientRect().left + cv.clientWidth / 2, clientY: cv.getBoundingClientRect().top + cv.clientHeight / 2}).then(showInfo).catch(() => {}); paint(); };
  const poll = async () => {
    clearTimeout(timer);
    try {
      const d = await api('map'); if (dead) return;
      M.step = d.step; M.failure = d.failure;
      if (d.map && (!M.meta || M.meta.id !== d.map.id)) {
        if (M.meta && (M.meta.width !== d.map.width || M.meta.height !== d.map.height)) { M.scale = 0; M.tiles.clear(); }
        M.meta = d.map; const i = await api(`map/${d.map.id}/info`); if (dead) return;
        i.towns.sort((a, b) => b.p - a.p); M.info = i; paint(); goal();
      }
      showStep();
    } catch (e) { if (!M.meta) { M.failure = e.message; showStep(); } }
    if (!dead) timer = setTimeout(poll, M.step || !M.meta ? 1500 : 20000);
  };
  const size = new ResizeObserver(() => { const k = devicePixelRatio || 1, whole = M.meta && M.scale && Math.abs(M.scale - fit()) < 1e-6; cv.width = Math.round(box.clientWidth * k); cv.height = Math.round(box.clientHeight * k); if (whole) M.scale = 0; render(); });
  size.observe(box);
  M.page = {paint, poll, goal};
  const toggle = (key, text) => h('label', {class: 'row nowrap'}, h('input', {type: 'checkbox', checked: M[key], onchange: (e) => { M[key] = e.target.checked; paint(); }}), t(text));
  showStep(); goal(); document.fonts.load('15px "OpenTTD Sans"').then(paint).catch(() => {});
  (M.stale ? api('map', {}).catch(() => {}) : Promise.resolve()).then(() => { M.stale = false; poll(); });
  pageCleanup = () => { dead = true; clearTimeout(timer); size.disconnect(); if (M.page && M.page.paint === paint) M.page = null; };
  return [h('div', {class: 'bar'}, h('h2', {}, t('map')), h('div', {class: 'grow'}, label), toggle('names', 'towns'), toggle('stations', 'stations'), button(t('map_refresh'), act(async () => { await api('map', {}); await poll(); }), 'small')), S.game.script || !S.game.connected ? null : h('div', {class: 'bar'}, h('span', {class: 'soft grow'}, t('map_editing_off')), button(t('editing_on'), turnEditingOn, 'small')), box];
};
