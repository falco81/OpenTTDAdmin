'use strict';
/* Messages: sending, automatic messages, and templates with a visual editor. */

const MSG_COLOURS = {black: '#101010', gray: '#626562', silver: '#c8c8c8', red: '#fc0000', brown: '#a46040', ltbrown: '#b0b084', orange: '#fcb030', gold: '#fcc000', yellow: '#fcf880', green: '#90e05c', dkgreen: '#b4cc7c', blue: '#3890e8', ltblue: '#80c4fc', dkblue: '#8484a4', purple: '#a888e0', cream: '#d49480'};
const MSG_FONTS = ['n', 'b', 'm', 't'];
// Pictures of the game, they have places of their own in its font.
const MSG_ICONS = {train: '\ue2b4', bus: '\ue2b6', lorry: '\ue2b5', plane: '\ue2b7', ship: '\ue2b8', check: '\ue2ac', cross: '\ue2ad', town: '\ue29b', city: '\ue29c'};
const ICON_CHARS = Object.values(MSG_ICONS).join('');
const MSG_VIAS = ['news', 'window', 'chat'], MSG_TABS = ['send', 'auto', 'templates', 'history'];
const MAX_PIECES = 81;
Object.assign(S, {messages: null, msgTab: 'send', msg: {via: 'news', to: 'all', text: '', template: '', align: ''}, tpl: null, sampleText: ''});

const msgDo = (body) => api('messages', body);
async function loadMessages() { S.messages = await api('messages'); if (!templateById(S.msg.template)) S.msg.template = (S.messages.templates[0] || {}).id; }
const templateById = (id) => S.messages && S.messages.templates.find((x) => x.id === id);
const templateName = (x) => (x ? x.name || t('tpl_' + x.builtin) : '–');
const eventOf = (key) => S.messages.events.find((e) => e.key === key);

/* ---- drawing like the game ---- */
const PLACEHOLDER = /\{(\w+)\}/g;
const fillText = (s, vars) => s.replace(PLACEHOLDER, (p, k) => (k in vars ? vars[k] : p));
function sampleVars(more) {
  const top = [...S.companies].sort((a, b) => b.value - a.value), rank = (i) => (top[i] ? `${top[i].name} (£${top[i].value.toLocaleString('en-GB')})` : '–');
  const now = new Date(), d = /^(\d+)-(\d+)-(\d+)$/.exec(S.game.date || '1950-01-01');
  return {server: S.game.server || 'OpenTTD', date: `${+d[3]} ${['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'][d[2] - 1]} ${+d[1]}`, year: String(+d[1]), time: `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}`,
    players: String(S.clients.filter((c) => !c.web).length), companies: String(S.companies.length), player: (S.clients.find((c) => !c.web) || {name: 'Alice'}).name, company: top[0] ? top[0].name : 'Alice Transport', previous: top[1] ? top[1].name : 'Bob Transport', town: 'Springfield', value: '1,000', first: rank(0), second: rank(1), third: rank(2), rules: (S.messages && S.messages.rulesText) || t('gr_none'), ...more};
}
const pieceSpan = (p, more) => h('span', {class: `mf-${p.f || 'n'}${(p.c || 'black') === 'black' ? '' : ' lit'}`, style: {color: MSG_COLOURS[p.c || 'black']}, ...more}, p.t);
/** A message as players see it. */
function paper(lines, vars, via = 'news', cls = '') {
  if (via === 'chat') return h('div', {class: 'paper chat-paper ' + cls}, fillText(vars.text || '', vars).split('\n').filter((l) => l.trim()).map((l) => h('div', {}, l)));
  const all = {...vars, text: fillText(vars.text || '', vars)}, rows = [];
  for (const l of lines) { let row = []; rows.push(row); for (const p of l) fillText(p.t, all).split('\n').forEach((x, i) => { if (i) rows.push(row = []); row.push({...p, t: x}); }); }
  return h('div', {class: `paper ${via} ${cls}`}, via === 'window' ? h('div', {class: 'paper-title'}, 'Information') : h('div', {class: 'paper-date', 'aria-hidden': 'true'}, vars.date), h('div', {class: 'paper-text'}, rows.map((r) => h('div', {}, r.some((p) => p.t) ? r.map((p) => pieceSpan(p)) : h('span', {class: 'mf-n'}, '\u00a0')))));
}
/** How many pieces the game script needs; the same rules as in messages.go. */
function countPieces(lines) {
  let n = 0;
  lines.forEach((l, i) => {
    let last = null, len = 0;
    for (const p of l) for (const ch of p.t) {
      const f = p.f || 'n', c = /[ \u00a0]/.test(ch) && last && last.f === f ? last.c : p.c || 'black', icon = ICON_CHARS.includes(ch);
      if (!last || icon || last.f !== f || last.c !== c) n++;
      last = {f, c}; len++;
    }
    if (!len && i < lines.length - 1) n++;
  });
  return n;
}

/* ---- pictures and big letters ---- */
const PICTURES = {
  rails: ['brown', '='.repeat(46)],
  bus: ['orange', '   ____________________   \n  |[] | [] [] [] [] [] \\  \n  |   |                 | \n  |___|___ ________ ____| \n      (O)        (O)      '],
  lorry: ['blue', '   ______________         \n  |              | ____   \n  |              ||  [_\\_ \n  |______________||______|\n    (O)(O)          (O)   '],
  ship: ['red', '            ||  ||            \n       _____||__||____        \n      | o  o  o  o  o |       \n \\----------------------/     \n  \\____________________/      \n~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~'],
  plane: ['blue', '         __|__         \n  --o--o--(_)--o--o--  '],
  house: ['brown', '     ____||    \n    /      \\   \n   /________\\  \n   | []  [] |  \n   |___||___|  '],
  star: ['gold', '    .    \n ._/ \\_. \n  \\   /  \n  /_^_\\  '],
  frame: ['gray', '+--------------------------------------------+']
};
const LETTERS = {A: ' ## |#  #|####|#  #|#  #', B: '### |#  #|### |#  #|### ', C: ' ###|#   |#   |#   | ###', D: '### |#  #|#  #|#  #|### ', E: '####|#   |### |#   |####', F: '####|#   |### |#   |#   ', G: ' ###|#   |# ##|#  #| ###', H: '#  #|#  #|####|#  #|#  #', I: '###| # | # | # |###', J: '  ##|   #|   #|#  #| ## ', K: '#  #|# # |##  |# # |#  #', L: '#   |#   |#   |#   |####', M: '#   #|## ##|# # #|#   #|#   #', N: '#   #|##  #|# # #|#  ##|#   #', O: ' ## |#  #|#  #|#  #| ## ', P: '### |#  #|### |#   |#   ', Q: ' ##  |#  # |#  # |# ## | ## #', R: '### |#  #|### |# # |#  #', S: ' ###|#   | ## |   #|### ', T: '#####|  #  |  #  |  #  |  #  ', U: '#  #|#  #|#  #|#  #| ## ', V: '#   #|#   #|#   #| # # |  #  ', W: '#   #|#   #|# # #|## ##|#   #', X: '#   #| # # |  #  | # # |#   #', Y: '#   #| # # |  #  |  #  |  #  ', Z: '####|  # | #  |#   |####',
  0: ' ## |#  #|#  #|#  #| ## ', 1: ' # |## | # | # |###', 2: '### |   #| ## |#   |####', 3: '### |   #| ## |   #|### ', 4: '#  #|#  #|####|   #|   #', 5: '####|#   |### |   #|### ', 6: ' ## |#   |### |#  #| ## ', 7: '####|   #|  # | #  | #  ', 8: ' ## |#  #| ## |#  #| ## ', 9: ' ## |#  #| ###|   #| ## ', '-': '   |   |###|   |   ', '.': ' | | | |#', '!': '#|#|#| |#', '?': '### |   #| ## |    | #  ', ':': ' |#| |#| ', '+': '   | # |###| # |   ', ' ': '  |  |  |  |  '};
function bigLetters(text) {
  const all = [...plainText(text).toUpperCase()].filter((c) => LETTERS[c]).map((c) => LETTERS[c].split('|'));
  return all.length ? [0, 1, 2, 3, 4].map((i) => all.map((l) => l[i]).join('  ')).join('\n') : '';
}
/** Lines are centred in the game, so a picture keeps its shape only when they are equally long. */
function squared(text) { const l = text.split('\n'), w = Math.max(...l.map((x) => [...x].length)); return l.map((x) => x + ' '.repeat(w - [...x].length)).join('\n'); }

/* ---- the visual editor ---- */
const toCells = (lines) => lines.flatMap((l, i) => [...(i ? [{ch: '\n', c: 'black', f: 'n'}] : []), ...l.flatMap((p) => [...p.t].map((ch) => ({ch, c: p.c || 'black', f: p.f || 'n'})))]);
function toLines(cells) {
  const out = [[]];
  for (const x of cells) {
    if (x.ch === '\n') { out.push([]); continue; }
    const row = out[out.length - 1], last = row[row.length - 1];
    if (last && last.c === x.c && last.f === x.f) last.t += x.ch; else row.push({t: x.ch, c: x.c, f: x.f});
  }
  return out;
}
function visualEditor(state, changed) {
  let cells = state.cells, pen = null, composing = false;
  const area = h('div', {class: 'paper-text edit', contentEditable: 'true', role: 'textbox', 'aria-multiline': 'true', 'aria-label': t('tpl_look'), spellcheck: 'false', id: 'tpl-area'});
  const isBreak = (n) => n.nodeName === 'BR' && !n.dataset.end;
  const walk = (node, visit) => { for (const n of node.childNodes) { if (n.nodeType === 3 || n.nodeName === 'BR') { if (visit(n)) return true; } else if (walk(n, visit)) return true; } return false; };
  const size = (n) => (n.nodeType === 3 ? [...n.data].length : isBreak(n) ? 1 : 0);
  function offsetOf(node, at) {
    let n = 0;
    if (node.nodeType !== 3) { // a place between elements
      const stop = node.childNodes[at];
      if (!stop) { let found = false; walk(area, (x) => { if (node.contains(x)) found = true; else if (found || node.compareDocumentPosition(x) & 4) return true; n += size(x); return false; }); return n; }
      walk(area, (x) => { if (x === stop || stop.contains(x)) return true; n += size(x); return false; });
      return n;
    }
    walk(area, (x) => { if (x === node) { n += [...x.data.slice(0, at)].length; return true; } n += size(x); return false; });
    return n;
  }
  function selection() {
    const s = getSelection();
    if (!s.rangeCount || !area.contains(s.anchorNode)) return state.at || [cells.length, cells.length];
    const r = s.getRangeAt(0);
    return state.at = [offsetOf(r.startContainer, r.startOffset), offsetOf(r.endContainer, r.endOffset)];
  }
  function place(n) {
    let left = n, at = null;
    walk(area, (x) => { const k = size(x); if (x.nodeType === 3 && left <= k) { at = [x, [...x.data].slice(0, left).join('').length]; return true; } left -= k; return false; });
    return at || [area, area.childNodes.length];
  }
  function draw(at) {
    const kids = [];
    let run = '', style = null;
    const flush = () => {
      if (!run) return;
      const text = run; run = '';
      for (const part of text.split(/(\{\w+\})/)) if (part) kids.push(pieceSpan({...style, t: part}, {'data-c': style.c, 'data-f': style.f, ...(/^\{\w+\}$/.test(part) ? {class: `var mf-${style.f}${style.c === 'black' ? '' : ' lit'}`} : {})}));
    };
    for (const x of cells) { if (!style || style.c !== x.c || style.f !== x.f) { flush(); style = x; } run += x.ch; }
    flush();
    if (!cells.length || cells[cells.length - 1].ch === '\n') { const b = h('br'); b.dataset.end = '1'; kids.push(b); }
    area.replaceChildren(...kids);
    if (at) {
      state.at = at;
      const r = document.createRange(), s = getSelection();
      r.setStart(...place(at[0])); r.setEnd(...place(at[1]));
      s.removeAllRanges(); s.addRange(r);
    }
  }
  function read() {
    const out = [];
    walk(area, (n) => {
      if (isBreak(n)) { out.push({ch: '\n', c: 'black', f: 'n'}); return false; }
      if (n.nodeType !== 3) return false;
      const s = n.parentElement.closest('[data-c]'), style = s ? {c: s.dataset.c, f: s.dataset.f} : styleAt(out.length);
      for (const ch of n.data) out.push({ch, ...style});
      return false;
    });
    return out;
  }
  const styleAt = (i) => { const x = pen || (cells[i - 1] && cells[i - 1].ch !== '\n' ? cells[i - 1] : cells[i] && cells[i].ch !== '\n' ? cells[i] : cells[i - 1]) || {c: 'black', f: 'b'}; return {c: x.c, f: x.f}; };
  /** Every change goes through here, so that it can be taken back. */
  function change(next, at, typing) {
    if (!(typing && state.typing)) { state.undo.push([cells, selection()]); if (state.undo.length > 200) state.undo.shift(); }
    state.typing = typing; state.redo = [];
    cells = state.cells = next;
    draw(at); tools(); changed();
  }
  function insert(text, style, typing) {
    const [a, b] = selection(), use = style || styleAt(a);
    const add = [...text.replace(/\r\n?/g, '\n').replace(/\t/g, '    ')].filter((ch) => ch === '\n' || ch >= ' ').map((ch) => ({ch, ...use}));
    change([...cells.slice(0, a), ...add, ...cells.slice(b)], [a + add.length, a + add.length], typing);
  }
  /** Puts a picture on lines of its own. */
  function insertBlock(text, colour) {
    const [a, b] = selection(), before = a > 0 && cells[a - 1].ch !== '\n' ? '\n' : '', after = b < cells.length && cells[b].ch !== '\n' ? '\n' : '';
    insert(before + squared(text) + after, {c: colour, f: 'm'});
    area.focus();
  }
  function step(from, to) {
    if (!from.length) return;
    to.push([cells, selection()]);
    const [c, at] = from.pop();
    state.typing = false; cells = state.cells = c;
    draw(at); tools(); changed();
  }
  function restyle(style) {
    const [a, b] = selection();
    area.focus();
    if (a === b) { pen = {...styleAt(a), ...style}; draw([a, b]); tools(); return; }
    change(cells.map((x, i) => (i >= a && i < b && x.ch !== '\n' ? {...x, ...style} : x)), [a, b]);
  }
  area.addEventListener('beforeinput', (e) => {
    const kind = e.inputType;
    if (composing || e.isComposing) return;
    e.preventDefault();
    if (kind === 'historyUndo') return step(state.undo, state.redo);
    if (kind === 'historyRedo') return step(state.redo, state.undo);
    if (kind === 'insertParagraph' || kind === 'insertLineBreak') return insert('\n');
    if (kind.startsWith('delete')) {
      const [s] = e.getTargetRanges(); let [a, b] = selection();
      if (a === b && s) { a = offsetOf(s.startContainer, s.startOffset); b = offsetOf(s.endContainer, s.endOffset); }
      if (a === b && kind === 'deleteContentBackward') a = Math.max(0, a - 1);
      if (a !== b) change([...cells.slice(0, a), ...cells.slice(b)], [a, a], kind === 'deleteContentBackward' && b - a === 1);
      return undefined;
    }
    const text = e.data != null ? e.data : e.dataTransfer ? e.dataTransfer.getData('text/plain') : '';
    if (!text) return undefined;
    if (/\n/.test(text) && / {2}/.test(text)) return insertBlock(text.replace(/\r\n?/g, '\n').replace(/\n+$/, ''), styleAt(selection()[0]).c);
    return insert(text, null, kind === 'insertText' && text.length === 1);
  });
  area.addEventListener('compositionstart', () => { composing = true; });
  area.addEventListener('compositionend', () => { composing = false; const at = selection(); const next = read(); change(next, at); });
  area.addEventListener('keydown', (e) => {
    const k = e.key.toLowerCase();
    if ((e.ctrlKey || e.metaKey) && !e.altKey && (k === 'z' || k === 'y')) { e.preventDefault(); if (k === 'y' || e.shiftKey) step(state.redo, state.undo); else step(state.undo, state.redo); } else if (/^(arrow|home|end|page)/.test(k)) { pen = null; state.typing = false; }
  });
  area.addEventListener('mousedown', () => { pen = null; state.typing = false; });
  area.addEventListener('dragstart', (e) => e.preventDefault());
  const moved = () => { if (!area.isConnected) { document.removeEventListener('selectionchange', moved); return; } if (area.contains(getSelection().anchorNode)) { selection(); tools(); } };
  document.addEventListener('selectionchange', moved);

  const hold = (e) => e.preventDefault(); // a click on a tool keeps the selected text
  const tool = (label, content, run, more) => h('button', {type: 'button', class: 'btn small', title: label, 'aria-label': label, onmousedown: hold, onclick: run, ...more}, content);
  const font = h('div', {class: 'seg plain', role: 'group', 'aria-label': t('font')}, MSG_FONTS.map((f) => h('button', {type: 'button', 'data-v': f, title: t('font_help_' + f), onmousedown: hold, onclick: () => restyle({f})}, t('font_' + f))));
  const swatches = h('div', {class: 'swatches', role: 'group', 'aria-label': t('colour')}, Object.entries(MSG_COLOURS).map(([c, x]) => h('button', {type: 'button', 'data-v': c, title: t('mc_' + c), 'aria-label': t('mc_' + c), style: {background: x}, onmousedown: hold, onclick: () => restyle({c})})));
  const undo = tool(t('undo'), '↶', () => step(state.undo, state.redo)), redo = tool(t('redo'), '↷', () => step(state.redo, state.undo));
  function tools() {
    const [a, b] = state.at || [0, 0], now = pen || (a === b ? styleAt(a) : cells[a] || {});
    for (const [group, v] of [[font, now.f], [swatches, now.c]]) for (const x of group.children) x.setAttribute('aria-pressed', String(x.dataset.v === v));
    undo.disabled = !state.undo.length; redo.disabled = !state.redo.length;
  }
  const bar = h('div', {class: 'tools', role: 'toolbar', 'aria-label': t('tools')}, font, swatches,
    h('div', {class: 'row'}, Object.entries(MSG_ICONS).map(([k, ch]) => tool(t('mi_' + k), h('span', {class: 'mf-icon'}, ch), () => { area.focus(); insert(ch); }))),
    h('div', {class: 'row'},
      tool(t('put_value_help'), t('put_value') + ' ▾', (e) => popup(e, ['text', ...S.messages.vars].map((v) => [`{${v}}  ${t('mv_' + v)}`, () => { area.focus(); insert(`{${v}}`); }]))),
      tool(t('put_picture'), t('put_picture') + ' ▾', (e) => popup(e, Object.entries(PICTURES).map(([k, [c, text]]) => [t('pic_' + k), () => insertBlock(text, c)]))),
      tool(t('put_letters_help'), t('put_letters'), act(async () => { const at = selection(); const r = await ask({title: t('put_letters'), help: t('put_letters_help'), ok: t('insert'), fields: h('label', {class: 'field'}, t('text'), h('input', {name: 'text', required: true, maxlength: '10'})), check: (d) => (bigLetters(d.text) ? null : t('put_letters_none'))}); if (r) { state.at = at; draw(at); insertBlock(bigLetters(r.text), 'red'); } })),
      undo, redo));
  draw(); tools();
  return [bar, area];
}

/* ---- the page ---- */
function scriptNote() {
  const g = S.game;
  if (!g.connected || g.styled) return null;
  return h('div', {class: 'note row', style: {marginBottom: '18px'}}, h('div', {class: 'grow', style: {flexBasis: '320px'}}, h('b', {}, t(g.script ? 'msg_old_title' : 'msg_off_title')), h('div', {}, t(g.script ? 'msg_old_help' : 'msg_off_help'))),
    button(t(S.busyEditing ? 'working' : g.script ? 'msg_reload' : 'editing_on'), turnEditingOn, 'go', {disabled: !!S.busyEditing, 'data-focus': 'editing'}));
}
PAGES.messages = () => {
  const head = [header(t('messages')), offlineNote(), scriptNote()];
  if (!S.messages) return [...head, h('div', {class: 'empty'}, t('loading'))];
  if (S.tpl) return [...head, ...templateEditor()];
  return [...head, h('div', {class: 'tabs-row'}, segment(S.msgTab, MSG_TABS.map((x) => [x, t('msg_tab_' + x)]), (v) => { S.msgTab = v; drawView(); })), {send: sendPage, auto: autoPage, templates: templatesPage, history: historyPage}[S.msgTab]()].flat(9);
};
const thumb = (x, via) => paper(x.lines, sampleVars({text: t('msg_sample')}), via === 'window' ? 'window' : 'news', 'mini');
/** Pictures of all templates to choose from. */
function templatePicker(value, via, pick, name) {
  return h('div', {class: 'picker', role: 'radiogroup', 'aria-label': t('template')}, S.messages.templates.map((x) => h('label', {class: 'pick'}, h('input', {type: 'radio', name, value: x.id, checked: x.id === value, onchange: () => pick(x.id)}), h('span', {class: 'thumb', 'aria-hidden': 'true'}, thumb(x, via)), h('span', {}, templateName(x)))));
}
/** Buttons that write {player} and other values into a text. */
function valueButtons(vars, area) {
  return h('div', {class: 'values'}, h('span', {class: 'soft'}, t('put_value')), vars.map((v) => h('button', {type: 'button', class: 'chip', title: `{${v}}`, onmousedown: (e) => e.preventDefault(), onclick: () => { const i = area(); i.focus(); i.setRangeText(`{${v}}`, i.selectionStart, i.selectionEnd, 'end'); i.dispatchEvent(new Event('input', {bubbles: true})); }}, t('mv_' + v))));
}
const fallbackToast = (r) => (r.fallback ? toast(t('msg_sent_chat', t('e_' + r.fallback)), true) : toast(t('msg_sent')));

const MSG_ALIGN = [['left', 'al_left'], ['', 'al_middle'], ['right', 'al_right']];
/** How the text lies in the window. The chat is always on the left. */
const alignField = (m, change) => h('div', {class: 'field'}, h('b', {}, t('align')), h('div', {class: 'seg plain', role: 'group', 'aria-label': t('align')}, MSG_ALIGN.map(([v, k]) => h('button', {type: 'button', 'data-focus': 'al-' + (v || 'middle'), 'aria-pressed': String((m.align || '') === v), onclick: (e) => { m.align = v; for (const b of e.currentTarget.parentNode.children) b.setAttribute('aria-pressed', String(b === e.currentTarget)); change(); }}, t(k)))));
/** Shows a message the way the server lays it out. Until the answer comes, or without one, the browser does it. */
function drawPreview(box, m, vars) {
  const x = templateById(m.template), lines = x ? x.lines : [[{t: '{text}', f: 'b'}]], all = sampleVars({...vars, text: m.text});
  clearTimeout(box.timer);
  if (!box.shown || m.via === 'chat') box.replaceChildren(paper(lines, all, m.via));
  box.shown = m.via !== 'chat';
  if (m.via === 'chat') return;
  const turn = box.turn = (box.turn || 0) + 1;
  box.timer = setTimeout(async () => {
    let r;
    try { r = await api('messages', {action: 'preview', via: m.via, align: m.align || '', use: m.template, text: m.text, vars: all}); } catch (e) { r = {pages: [], error: e.message}; }
    if (turn !== box.turn) return;
    box.replaceChildren(...(r.error ? [h('div', {class: 'note bad'}, r.error), paper(lines, all, m.via)] : r.pages.map((p) => paper(p, {date: all.date}, m.via))), r.pages.length > 1 ? h('p', {class: 'soft hint'}, t('msg_pages', r.pages.length)) : '');
  }, box.timer ? 250 : 0);
}

/** The parts of a form for one message, on the page and in the window over the live game. */
function composer(m, redraw, id) {
  const targets = () => [['all', t('everyone')], ...S.companies.map((c) => ['company:' + c.id, `${t('company')}: ${c.name}`]), ...(m.via === 'news' ? [] : S.clients.map((c) => ['player:' + c.id, `${t('player')}: ${c.name}`]))];
  if (!targets().some(([v]) => v === m.to)) m.to = 'all';
  const show = h('div', {class: 'preview'}), look = () => drawPreview(show, {...m, text: m.text || t('msg_sample')});
  const text = h('textarea', {rows: '4', maxlength: '600', id, 'aria-label': t('message'), placeholder: t('msg_text_hint'), oninput: (e) => { m.text = e.target.value; look(); }}, m.text);
  look();
  const how = h('div', {class: 'fields3'}, h('div', {class: 'field'}, h('b', {}, t('msg_via')), segment(m.via, MSG_VIAS.map((v) => [v, t('via_' + v)]), (v) => { m.via = v; redraw(); }), h('span', {class: 'soft hint'}, t('via_help_' + m.via))),
    h('label', {class: 'field'}, h('b', {}, t('to')), h('select', {'data-focus': 'msgto', onchange: (e) => { m.to = e.target.value; }}, targets().map(([v, l]) => h('option', {value: v, selected: v === m.to}, l)))));
  return {how, show, look, align: m.via === 'chat' ? null : alignField(m, look), text: h('div', {class: 'field'}, h('b', {}, t('message')), text, valueButtons(S.messages.vars, () => text))};
}
async function sendMessage(m) {
  const [to, id] = m.to.split(':');
  fallbackToast(await msgDo({action: 'send', via: m.via, to, client: to === 'player' ? +id : 0, company: to === 'company' ? +id : 0, use: m.template, align: m.via === 'chat' ? '' : m.align || '', text: m.text}));
  m.text = '';
}
/** Sends a message without leaving the live game. */
async function liveMessage() {
  await loadMessages();
  const m = S.msg, box = h('div', {class: 'stack', style: {gap: '18px'}});
  let wrong = '';
  const draw = () => {
    const c = composer(m, draw, 'live-text');
    box.replaceChildren(...[wrong ? h('div', {class: 'note bad', role: 'alert'}, wrong) : null, c.text, c.how,
      m.via === 'chat' ? null : h('label', {class: 'field'}, h('b', {}, t('template')), h('select', {onchange: (e) => { m.template = e.target.value; c.look(); }}, S.messages.templates.map((x) => h('option', {value: x.id, selected: x.id === m.template}, templateName(x))))), c.align,
      h('div', {class: 'field'}, h('b', {}, t('preview')), c.show)].filter(Boolean));
  };
  for (;;) {
    draw();
    if (!await ask({title: t('live_message'), ok: t('send'), wide: true, first: 'textarea', fields: box})) break;
    try { await sendMessage(m); break; } catch (e) { wrong = e.message; } // the dialog opens again with everything in it
  }
  const frame = $('stage') && $('stage').querySelector('iframe'); if (frame) frame.contentWindow.focus();
}

function sendPage() {
  const m = S.msg, {how, show, look, text, align} = composer(m, drawView, 'msg-text');
  return h('div', {class: 'split msg-split'}, h('section', {class: 'sheet'}, h('form', {class: 'pad stack', style: {gap: '16px'}, onsubmit: act(async () => { await sendMessage(m); await loadMessages(); drawView(); })},
    how, text, align,
    m.via === 'chat' ? null : h('div', {class: 'field'}, h('b', {}, t('template')), templatePicker(m.template, m.via, (v) => { m.template = v; look(); }, 'msg-template')),
    h('div', {class: 'row'}, h('button', {class: 'btn go', disabled: !S.game.connected}, t('send'))))),
  h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {}, t('preview'))), h('div', {class: 'pad'}, show)));
}

/* ---- automatic messages ---- */
const weekdayName = (d, form = 'short') => new Date(Date.UTC(2023, 0, 1 + d)).toLocaleDateString(locale(), {weekday: form, timeZone: 'UTC'});
const niceDate = (d) => new Date(`2024-${d}T00:00:00Z`).toLocaleDateString(locale(), {day: 'numeric', month: 'long', timeZone: 'UTC'});
/** What must happen, in one sentence. */
function ruleWhen(r) {
  const days = r.days || [];
  const parts = [t('evw_' + r.event, r.event === 'interval' ? num(r.minutes) : r.event === 'chat_word' ? r.words || '–' : r.event === 'daily' ? `${r.time}${days.length ? ' · ' + [1, 2, 3, 4, 5, 6, 0].filter((d) => days.includes(d)).map((d) => weekdayName(d)).join(', ') : ''}` : r.event === 'calendar' ? `${niceDate(r.date)} ${r.time}` : num(r.number))];
  if (r.minPlayers) parts.push(t('rule_players', num(r.minPlayers)));
  if (r.cooldown) parts.push(t('rule_cooldown', num(r.cooldown)));
  return parts.join(' · ');
}
const ruleText = (r) => (r.texts.length ? r.texts[0] : t('evt_' + r.event));
const saveRule = (r) => msgDo({action: 'rule', rule: r}).then(async () => { await loadMessages(); drawView(); });
function autoPage() {
  const groups = [...new Set(S.messages.events.map((e) => e.group))];
  const row = (r) => h('div', {class: 'rule' + (r.enabled ? ' on' : '')},
    toggle(r.enabled, r.name || t('ev_' + r.event), (v) => act(async () => { try { await saveRule({...r, enabled: v, texts: r.texts.length ? r.texts : [t('evt_' + r.event)]}); } catch (e) { drawView(); throw e; } })(), 'rule-' + r.id),
    h('div', {class: 'grow rule-main'}, h('b', {}, r.name || t('ev_' + r.event)), h('div', {class: 'soft hint'}, ruleWhen(r)), h('div', {class: 'rule-text'}, ruleText(r).split('\n')[0], r.texts.length > 1 ? h('span', {class: 'tag'}, t('rule_more', r.texts.length - 1)) : null)),
    h('div', {class: 'rule-tags'}, h('span', {class: 'tag'}, t('via_' + r.via)), h('span', {class: 'tag'}, t('to_' + r.to)), r.via === 'chat' ? null : [r.align ? h('span', {class: 'tag'}, t('al_' + r.align)) : null, h('span', {class: 'tag'}, templateName(templateById(r.template)))]),
    button(t('edit'), act(() => editRule(r)), 'small', {'data-focus': 're-' + r.id}),
    more(() => [r.name || t('ev_' + r.event), [t('rule_try'), () => tryRule(r)], [t('duplicate'), () => editRule({...r, id: '', enabled: false})], null, [t('remove'), async () => { if (await ask({title: t('rule_remove'), help: t('rule_remove_help'), ok: t('remove'), bad: true})) { await msgDo({action: 'rule_delete', id: r.id}); await loadMessages(); drawView(); } }, 'bad']], 'rm-' + r.id));
  return [h('div', {class: 'row', style: {margin: '0 0 18px'}}, h('p', {class: 'soft grow', style: {flexBasis: '320px'}}, t('auto_help')), button(t('rule_add'), act(() => editRule(null)), 'go', {'data-focus': 'ruleadd'})),
    h('div', {class: 'stack'}, groups.map((g) => { const list = S.messages.rules.filter((r) => (eventOf(r.event) || {}).group === g); return list.length ? h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('evg_' + g)), h('span', {class: 'soft'}, t('rules_on', list.filter((r) => r.enabled).length, list.length))), list.map(row)) : null; }))];
}
async function tryRule(r) {
  const to = [...S.clients.map((c) => [String(c.id), c.name + (c.web ? ` (${t('live')})` : '')]), ...(r.to === 'player' ? [] : [['0', t('everyone')]])];
  if (!to.length) throw new ApiError(t('try_nobody'));
  const d = await ask({title: t('rule_try'), help: t('rule_try_help'), ok: t('send'), fields: h('label', {class: 'field'}, t('to'), h('select', {name: 'to'}, to.map(([v, l]) => h('option', {value: v}, l))))});
  if (d) fallbackToast(await msgDo({action: 'test', client: +d.to, rule: {...r, texts: r.texts.length ? r.texts : [t('evt_' + r.event)]}}));
}
async function editRule(old) {
  const r = old ? structuredClone(old) : {id: '', event: 'interval', name: '', enabled: true};
  const fresh = (key) => { const e = eventOf(key), like = S.messages.rules.find((x) => x.event === key) || {}; Object.assign(r, {event: key, via: like.via || 'chat', to: like.to || e.to[0], align: like.align || '', template: like.template || S.messages.templates[0].id, number: e.number ? e.number[0] : 0, delay: e.delay, cooldown: 0, minPlayers: 0, minutes: 60, time: '20:00', days: [], date: '12-24', words: '!rules', texts: [t('evt_' + key)]}); };
  if (!old) fresh(r.event);
  if (!r.texts.length) r.texts = [t('evt_' + r.event)];
  r.days = r.days || [];
  const box = h('div', {class: 'stack', style: {gap: '18px'}});
  let last = null, shown = 0, wrong = '';
  function draw() {
    const e = eventOf(r.event);
    if (r.to === 'player' && r.via === 'news') r.via = 'window';
    const field = (label, control, help) => h('label', {class: 'field'}, h('b', {}, label), control, help ? h('span', {class: 'soft hint'}, help) : null);
    const number = (key, min, max, label, help) => field(label, h('input', {type: 'number', min: String(min), max: String(max), required: true, value: String(r[key]), oninput: (ev) => { r[key] = +ev.target.value; }}), help);
    const pick = (value, options, set) => h('select', {onchange: (ev) => { set(ev.target.value); draw(); }}, options.map(([v, l]) => h('option', {value: v, selected: v === value}, l)));
    const show = h('div', {class: 'preview'}), look = () => drawPreview(show, {via: r.via, align: r.align, template: r.template, text: r.texts[shown] || ''}, {...(r.event.startsWith('contest') ? {contest: t('grc_value')} : {}), value: r.event === 'contest_start' ? new Date(Date.now() + 6e8).toISOString().slice(0, 10) + ' 20:00' : r.event === 'map_change' ? '10' : r.event === 'company_value' || r.event === 'company_leader' ? '£' + Math.max(r.number, 1000000).toLocaleString('en-GB') : r.event === 'server_slow' ? '50 %' : (r.number || 1000).toLocaleString('en-GB')}); 
    const areas = r.texts.map((x, i) => h('textarea', {rows: '3', maxlength: '600', 'aria-label': `${t('message')} ${i + 1}`, onfocus: (ev) => { last = ev.target; shown = i; look(); }, oninput: (ev) => { r.texts[i] = ev.target.value; shown = i; look(); }}, x));
    last = areas[shown] || areas[0]; look();
    box.replaceChildren(...[
      wrong ? h('div', {class: 'note bad', role: 'alert'}, wrong) : null,
      h('div', {class: 'fields3'},
        old && old.id ? null : field(t('rule_event'), h('select', {onchange: (ev) => { shown = 0; const n = r.name; fresh(ev.target.value); r.name = n; draw(); }}, [...new Set(S.messages.events.map((x) => x.group))].map((g) => h('optgroup', {label: t('evg_' + g)}, S.messages.events.filter((x) => x.group === g).map((x) => h('option', {value: x.key, selected: x.key === r.event}, t('ev_' + x.key))))))),
        field(t('rule_name'), h('input', {type: 'text', maxlength: '60', value: r.name || '', placeholder: t('ev_' + r.event), oninput: (ev) => { r.name = ev.target.value; }}))),
      h('p', {class: 'soft'}, t('evh_' + r.event)),
      h('div', {class: 'fields3'},
        e.number ? number('number', e.number[1], e.number[2], t('evn_' + r.event)) : null,
        r.event === 'interval' ? number('minutes', 1, 100000, t('rule_minutes')) : null,
        r.event === 'chat_word' ? field(t('rule_words'), h('input', {type: 'text', maxlength: '300', required: true, value: r.words, oninput: (ev) => { r.words = ev.target.value; }}), t('rule_words_help')) : null,
        r.event === 'calendar' ? field(t('rule_date'), h('input', {type: 'date', required: true, value: '2024-' + r.date, oninput: (ev) => { if (ev.target.value) r.date = ev.target.value.slice(5); }}), t('rule_date_help')) : null,
        ['daily', 'calendar'].includes(r.event) ? field(t('time'), h('input', {type: 'time', required: true, value: r.time, oninput: (ev) => { r.time = ev.target.value.slice(0, 5); }}), t('plan_zone', S.messages.now, S.messages.zone)) : null,
        r.event === 'daily' ? h('div', {class: 'field'}, h('b', {}, t('rule_days')), h('div', {class: 'days'}, [1, 2, 3, 4, 5, 6, 0].map((d) => h('label', {}, h('input', {type: 'checkbox', checked: r.days.includes(d), onchange: (ev) => { r.days = r.days.filter((x) => x !== d); if (ev.target.checked) r.days.push(d); }}), weekdayName(d)))), h('span', {class: 'soft hint'}, t('rule_days_help'))) : null,
        number('minPlayers', 0, 255, t('rule_min'), t('rule_min_help')),
        r.event === 'server_stop' ? number('delay', 0, 45, t('rule_wait'), t('rule_wait_help')) : number('delay', 0, 600, t('rule_delay')),
        ['interval', 'daily', 'calendar', 'server_stop'].includes(r.event) ? null : number('cooldown', 0, 100000, t('rule_pause'), t('rule_pause_help'))),
      h('div', {class: 'field'}, h('b', {}, t('message')), areas.map((a, i) => h('div', {class: 'text-row'}, a, r.texts.length > 1 ? h('button', {type: 'button', class: 'icon', title: t('remove'), 'aria-label': t('remove'), onclick: () => { r.texts.splice(i, 1); shown = 0; draw(); }}, icon('trash')) : null)),
        valueButtons([...(e.vars || []), ...S.messages.vars], () => last), h('div', {}, button(t('rule_text_add'), () => { r.texts.push(''); shown = r.texts.length - 1; draw(); last.focus(); }, 'small')), r.texts.length > 1 ? h('span', {class: 'soft hint'}, t('rule_text_turns')) : null),
      h('div', {class: 'fields3'}, field(t('to'), pick(r.to, e.to.map((x) => [x, t('to_' + x)]), (v) => { r.to = v; })),
        field(t('msg_via'), pick(r.via, (r.to === 'player' ? ['window', 'chat'] : MSG_VIAS).map((v) => [v, t('via_' + v)]), (v) => { r.via = v; }), t('via_help_' + r.via)),
        r.via === 'chat' ? null : field(t('template'), pick(r.template, S.messages.templates.map((x) => [x.id, templateName(x)]), (v) => { r.template = v; }))), r.via === 'chat' ? null : alignField(r, look),
      h('div', {class: 'field'}, h('b', {}, t('preview')), show),
      h('div', {class: 'row', style: {justifyContent: 'space-between'}}, h('label', {class: 'row'}, h('input', {type: 'checkbox', checked: r.enabled, onchange: (ev) => { r.enabled = ev.target.checked; }}), t('rule_on')), button(t('rule_try'), act(() => tryRule(r)), 'small'))
    ].filter(Boolean));
  }
  for (;;) {
    draw();
    if (!await ask({title: old && old.id ? r.name || t('ev_' + r.event) : t('rule_add'), ok: t('save'), wide: true, fields: box})) return;
    try { await saveRule(r); toast(t('saved')); return; } catch (e) { wrong = e.message; } // the dialog opens again with everything in it
  }
}

/* ---- templates ---- */
function openTemplate(x, copy, name) {
  S.tpl = {id: copy ? '' : x.id, builtin: copy ? '' : x.builtin || '', name: name ? name : copy ? t('copy_of', templateName(x)) : x.name || '', cells: toCells(x.lines), undo: [], redo: [], via: 'news', first: ''};
  S.tpl.first = JSON.stringify([S.tpl.name, toLines(S.tpl.cells)]); if (copy) S.tpl.first = '';
  drawView(); scroller().scrollTop = 0;
}
function templatesPage() {
  const missing = S.messages.templates.filter((x) => x.builtin).length < 9;
  return [h('div', {class: 'row', style: {margin: '0 0 18px'}}, h('p', {class: 'soft grow', style: {flexBasis: '320px'}}, t('tpl_help')), missing ? button(t('tpl_missing'), act(async () => { await msgDo({action: 'template_original'}); await loadMessages(); drawView(); }), '', {'data-focus': 'tplmiss'}) : null,
    button(t('tpl_new'), () => openTemplate({lines: [[{t: '{text}', f: 'b'}], [], [{t: '{server}'}]]}, true, t('tpl_new_name')), 'go', {'data-focus': 'tplnew'})),
  h('div', {class: 'tpl-grid'}, S.messages.templates.map((x) => h('section', {class: 'sheet tpl'}, h('button', {type: 'button', class: 'thumb', 'aria-label': `${t('edit')}: ${templateName(x)}`, onclick: () => openTemplate(x)}, thumb(x)), h('div', {class: 'row'}, h('b', {class: 'grow'}, templateName(x)), button(t('edit'), () => openTemplate(x), 'small', {'data-focus': 'te-' + x.id}),
    more(() => [templateName(x), [t('duplicate'), () => openTemplate(x, true)], x.builtin ? [t('tpl_original'), async () => { if (await ask({title: t('tpl_original'), help: t('tpl_original_help'), ok: t('tpl_original')})) { await msgDo({action: 'template_original', id: x.id}); await loadMessages(); drawView(); } }] : false, null,
      [t('remove'), async () => { if (await ask({title: t('tpl_remove', templateName(x)), ok: t('remove'), bad: true})) { await msgDo({action: 'template_delete', id: x.id}); await loadMessages(); drawView(); } }, 'bad']], 'tm-' + x.id)))))];
}
function templateEditor() {
  const e = S.tpl, count = h('span', {class: 'soft'}), show = h('div', {class: 'preview'}), problem = h('div', {class: 'note bad', role: 'alert', hidden: true});
  const dirty = () => JSON.stringify([e.name, toLines(e.cells)]) !== e.first;
  const look = () => {
    const lines = toLines(e.cells), n = countPieces(lines), none = !lines.some((l) => l.some((p) => p.t.includes('{text}')));
    show.replaceChildren(paper(lines, sampleVars({text: S.sampleText || t('msg_sample')}), e.via));
    count.textContent = t('tpl_pieces', n, MAX_PIECES);
    const wrong = none ? t('e_msg_no_text') : n > MAX_PIECES ? t('e_msg_pieces') : '';
    problem.hidden = !wrong; problem.textContent = wrong; save.disabled = !!wrong;
  };
  const save = button(t('save'), act(async () => {
    const lines = toLines(e.cells).map((l) => l.map((p) => ({t: p.t, ...(p.c !== 'black' && {c: p.c}), ...(p.f !== 'n' && {f: p.f})})));
    await msgDo({action: 'template', template: {id: e.id, name: e.name, builtin: e.builtin, lines}});
    S.tpl = null; toast(t('saved')); await loadMessages(); drawView();
  }), 'go', {'data-focus': 'tplsave'});
  const back = act(async () => { if (dirty() && !await ask({title: t('tpl_leave'), ok: t('tpl_leave_ok'), bad: true})) return; S.tpl = null; drawView(); });
  const [bar, area] = visualEditor(e, look);
  look();
  return [h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('input', {type: 'text', class: 'grow', maxlength: '60', value: e.name, placeholder: e.builtin ? t('tpl_' + e.builtin) : t('name'), 'aria-label': t('name'), oninput: (ev) => { e.name = ev.target.value; }}), button(t('back'), back), save),
    bar, h('div', {class: 'desk'}, h('div', {class: 'paper news'}, h('div', {class: 'paper-date', 'aria-hidden': 'true'}, sampleVars().date), area)),
    h('div', {class: 'pad stack', style: {gap: '10px'}}, problem, h('div', {class: 'row'}, h('span', {class: 'soft grow', style: {flexBasis: '320px'}}, t('tpl_edit_help')), count))),
  h('section', {class: 'sheet', style: {marginTop: '20px'}}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('preview')), segment(e.via, ['news', 'window'].map((v) => [v, t('via_' + v)]), (v) => { e.via = v; drawView(); })),
    h('div', {class: 'pad stack', style: {gap: '14px'}}, h('label', {class: 'field'}, t('tpl_sample'), h('input', {type: 'text', maxlength: '600', value: S.sampleText, placeholder: t('msg_sample'), oninput: (ev) => { S.sampleText = ev.target.value; look(); }})), show))];
}
window.addEventListener('beforeunload', (e) => { if (S.tpl && JSON.stringify([S.tpl.name, toLines(S.tpl.cells)]) !== S.tpl.first) e.preventDefault(); });

/* ---- history ---- */
function historyPage() {
  const list = S.messages.log;
  return h('section', {class: 'sheet'}, h('div', {class: 'title'}, h('h2', {class: 'grow'}, t('msg_tab_history')), list.length ? button(t('bk_clear'), act(async () => { await msgDo({action: 'clear'}); await loadMessages(); drawView(); }), 'small', {'data-focus': 'msgclear'}) : null),
    list.length ? h('div', {class: 'table'}, h('table', {}, h('thead', {}, h('tr', {}, ['time', 'msg_from', 'to', 'message', 'msg_via'].map((k) => h('th', {}, t(k))))), h('tbody', {}, list.map((e) => h('tr', {}, h('td', {class: 'nowrap'}, when(e.time)), h('td', {}, e.event ? e.name || t('ev_' + e.event) : e.admin, e.event && e.admin ? h('span', {class: 'soft'}, ` · ${t('rule_trial')} (${e.admin})`) : null), h('td', {}, e.to === 'all' ? t('everyone') : e.to), h('td', {class: 'msg-cell'}, e.text), h('td', {}, t('via_' + (e.fallback ? 'chat' : e.via)), e.fallback ? h('div', {class: 'soft hint'}, t('e_' + e.fallback)) : null, e.error ? h('div', {class: 'bad-text hint'}, TEXT['e_' + e.error] ? t('e_' + e.error) : e.error) : null)))))) : h('div', {class: 'empty'}, t('msg_none')));
}
