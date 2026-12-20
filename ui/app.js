import { renderChatRow, renderMessage, displayName } from './lib/render.js';
import { visibleRange, sumRange } from './lib/vlist.js';

const $ = id => document.getElementById(id);
const api = {
  listChats: () => window.api_ListChats(),
  load: (chat, ts, id) => window.api_LoadMessages(chat, ts, id),
  send: (chat, text, quoted) => window.api_SendText(chat, text, quoted),
  markRead: chat => window.api_MarkRead(chat),
  state: () => window.api_State(),
  pair: () => window.api_Pair(),
  openMedia: (chat, id) => window.api_OpenMedia(chat, id),
};

const mediaURL = m => `media?chat=${encodeURIComponent(m.chat)}&id=${encodeURIComponent(m.id)}`;

const ROW_ESTIMATE = 48;
const OVERSCAN = 8;

const state = {
  chats: new Map(),  // jid -> chat
  open: null,        // open chat jid
  msgs: [],          // open chat's loaded messages, oldest first
  heights: [],       // measured (or estimated) height per message
  loadingOlder: false,
  noMoreOlder: false,
  pinned: true,      // user is following the bottom of the conversation
};

// ---------- screens ----------

// showQR: img set = show the code; code '' = expired (offer reload);
// otherwise waiting for the first code (offer reload if none comes in 60s).
let qrWaitTimer = 0;
function showQR(code, img) {
  $('main').hidden = true;
  $('qr-screen').hidden = false;
  clearTimeout(qrWaitTimer);
  const expired = !img && code === '';
  const waiting = !img && !expired;
  $('qr-reload').hidden = !expired;
  $('qr-wait').hidden = !waiting;
  if (img) $('qr-img').src = img; else $('qr-img').removeAttribute('src');
  if (waiting) qrWaitTimer = setTimeout(() => showQR('', ''), 60000);
}

function showMain() {
  $('qr-screen').hidden = true;
  $('main').hidden = false;
}

$('qr-reload').addEventListener('click', () => {
  $('qr-reload').hidden = true;
  $('qr-wait').hidden = false;
  api.pair();
});

function setConn(s) {
  $('conn').textContent = s === 'online' ? '' : s === 'offline' ? 'Offline: reconnecting…' : 'Connecting…';
}

// ---------- chat list ----------

function sortedChats() {
  return [...state.chats.values()].sort((a, b) => (b.pinned - a.pinned) || (b.lastTS - a.lastTS));
}

function renderChatList() {
  const q = $('search').value.trim().toLowerCase();
  const list = $('chat-list');
  const now = Date.now();
  const frag = document.createDocumentFragment();
  for (const c of sortedChats()) {
    if (c.archived) continue;
    if (q && !displayName(c).toLowerCase().includes(q)) continue;
    const row = renderChatRow(document, c, now);
    if (c.jid === state.open) row.classList.add('selected');
    frag.appendChild(row);
  }
  list.replaceChildren(frag);
}

$('search').addEventListener('input', renderChatList);
$('chat-list').addEventListener('click', e => {
  const row = e.target.closest('.chat-row');
  if (row) openChat(row.dataset.jid);
});

async function reloadChats() {
  const chats = await api.listChats() || [];
  state.chats = new Map(chats.map(c => [c.jid, c]));
  renderChatList();
}

// ---------- conversation (virtual list) ----------

const box = $('messages');

function renderRows() {
  const { start, end } = visibleRange(box.scrollTop, box.clientHeight, state.heights, OVERSCAN);
  const chat = state.chats.get(state.open) || {};
  const now = Date.now();
  const frag = document.createDocumentFragment();
  for (let i = start; i < end; i++) {
    const el = renderMessage(document, state.msgs[i], { isGroup: chat.isGroup, now, mediaURL });
    el.dataset.index = i;
    frag.appendChild(el);
  }
  $('rows').replaceChildren(frag);
  // measure what we rendered; if estimates were off, fix spacers
  let changed = false;
  for (const el of $('rows').children) {
    const i = +el.dataset.index;
    const st = getComputedStyle(el);
    const h = el.offsetHeight + parseFloat(st.marginTop) + parseFloat(st.marginBottom);
    if (Math.abs(h - state.heights[i]) > 0.5) { state.heights[i] = h; changed = true; }
  }
  $('pad-top').style.height = sumRange(state.heights, 0, start) + 'px';
  $('pad-bottom').style.height = sumRange(state.heights, end, state.heights.length) + 'px';
  return changed;
}

function atBottom() {
  return box.scrollHeight - box.scrollTop - box.clientHeight < 40;
}

// scrollToBottom jumps to the end. Row heights are only known after a row is
// rendered, so jumping can reveal rows whose real height differs from the
// estimate; repeat until the layout stops changing.
function scrollToBottom() {
  state.pinned = true;
  for (let i = 0; i < 8; i++) {
    box.scrollTop = box.scrollHeight;
    if (!renderRows()) break;
  }
  box.scrollTop = box.scrollHeight;
}

let rafPending = false;
let programmatic = false;
box.addEventListener('scroll', () => {
  if (!programmatic) state.pinned = atBottom(); // only the user's own scrolling un-pins
  if (rafPending) return;
  rafPending = true;
  requestAnimationFrame(() => {
    rafPending = false;
    const changed = renderRows();
    if (changed && state.pinned) {        // rows above resized: stay at the bottom
      programmatic = true;
      box.scrollTop = box.scrollHeight;
      requestAnimationFrame(() => { programmatic = false; });
    }
    if (box.scrollTop < 200) loadOlder();
  });
});

async function openChat(jid) {
  state.open = jid;
  state.msgs = [];
  state.heights = [];
  state.noMoreOlder = false;
  state.pinned = true;
  const chat = state.chats.get(jid);
  $('conv-name').textContent = chat ? displayName(chat) : jid;
  $('empty').hidden = true;
  $('composer').hidden = false;
  renderChatList();
  const page = await api.load(jid, 0, '') || [];
  if (state.open !== jid) return;
  state.msgs = page;
  state.heights = page.map(() => ROW_ESTIMATE);
  scrollToBottom();
  $('input').focus();
  markReadIfVisible();
}

async function loadOlder() {
  if (state.loadingOlder || state.noMoreOlder || !state.msgs.length) return;
  state.loadingOlder = true;
  const jid = state.open;
  const oldest = state.msgs[0];
  const page = await api.load(jid, oldest.ts, oldest.id) || [];
  state.loadingOlder = false;
  if (state.open !== jid) return;
  if (!page.length) { state.noMoreOlder = true; return; }
  const before = box.scrollHeight;
  state.msgs = page.concat(state.msgs);
  state.heights = page.map(() => ROW_ESTIMATE).concat(state.heights);
  renderRows();
  box.scrollTop += box.scrollHeight - before; // keep the view where it was
  renderRows();
}

function upsertOpenMessage(m) {
  const i = state.msgs.findIndex(x => x.id === m.id);
  if (i >= 0) { state.msgs[i] = { ...state.msgs[i], ...m }; renderRows(); return; }
  const stick = state.pinned || m.fromMe;
  state.msgs.push(m);
  state.heights.push(ROW_ESTIMATE);
  if (stick) scrollToBottom(); else renderRows();
}

function markReadIfVisible() {
  const c = state.chats.get(state.open);
  if (c && c.unread > 0 && document.hasFocus()) api.markRead(state.open);
}
window.addEventListener('focus', markReadIfVisible);

// ---------- media ----------

function msgOf(node) {
  const row = node.closest('.msg');
  return row && state.msgs.find(m => m.id === row.dataset.id);
}

$('rows').addEventListener('click', e => {
  const target = e.target.closest('[data-action]');
  if (!target) return;
  const m = msgOf(target);
  if (!m) return;
  switch (target.dataset.action) {
    case 'view': openViewer(mediaURL(m)); break;
    case 'open': api.openMedia(m.chat, m.id); break;
    case 'play': {
      const v = document.createElement('video');
      v.controls = true;
      v.autoplay = true;
      v.src = target.dataset.src;
      target.replaceChildren(v);
      delete target.dataset.action;
      break;
    }
  }
});

// a file that can't be fetched (expired on WhatsApp's servers) shows as such
$('rows').addEventListener('error', e => {
  const box = e.target.closest && e.target.closest('.media, .media-sticker, .media-audio');
  if (box) box.classList.add('failed');
}, true);

function openViewer(src) {
  const img = document.createElement('img');
  img.src = src;
  $('viewer').replaceChildren(img);
  $('viewer').hidden = false;
}
function closeViewer() {
  $('viewer').hidden = true;
  $('viewer').replaceChildren();
}
$('viewer').addEventListener('click', closeViewer);
document.addEventListener('keydown', e => { if (e.key === 'Escape' && !$('viewer').hidden) closeViewer(); });

// ---------- composer ----------

const input = $('input');
function autoGrow() {
  input.style.height = 'auto';
  input.style.height = Math.min(input.scrollHeight, 140) + 'px';
}
input.addEventListener('input', autoGrow);
input.addEventListener('keydown', e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    $('composer').requestSubmit();
  }
});
$('composer').addEventListener('submit', async e => {
  e.preventDefault();
  const text = input.value;
  if (!text.trim() || !state.open) return;
  input.value = '';
  autoGrow();
  try {
    // returns at once; the message arrives as a "msg" event (pending), then
    // "status" events (sent / read, or -1 = not sent)
    await api.send(state.open, text, '');
  } catch (err) {
    input.value = text; // give the text back so nothing is lost
    autoGrow();
    alert('Could not send: ' + err);
  }
});

// ---------- events from Go ----------

const handlers = {
  qr: p => showQR(p.code, p.img),
  paired: () => { clearTimeout(qrWaitTimer); showMain(); reloadChats(); },
  loggedOut: () => { state.open = null; state.chats.clear(); showQR(null, ''); },
  conn: p => setConn(p.state),
  chats: () => reloadChats(),
  chat: c => {
    state.chats.set(c.jid, c);
    renderChatList();
    if (c.jid === state.open) markReadIfVisible();
  },
  msg: m => {
    if (m.chat !== state.open) return;
    upsertOpenMessage(m);
    if (!m.fromMe) markReadIfVisible();
  },
  status: p => {
    if (p.chat !== state.open) return;
    const m = state.msgs.find(x => x.id === p.id);
    if (m && m.status !== p.status) { m.status = p.status; renderRows(); }
  },
  toast: p => showToast(p.text),
};

let toastTimer = 0;
function showToast(text) {
  $('toast').textContent = text;
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 4000);
}

window.slim = {
  emit(name, payload) {
    const h = handlers[name];
    if (h) try { h(payload); } catch (e) { console.error(name, e); }
  },
};

// ---------- start ----------

async function start() {
  const s = await api.state();
  setConn(s.conn);
  if (s.paired) {
    showMain();
    await reloadChats();
  } else {
    showQR(s.qrImg ? s.qr : null, s.qrImg);
  }
  if (window.ready) window.ready();
}
start();
