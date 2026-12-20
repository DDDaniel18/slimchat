import { renderChatRow, renderMessage, displayName, lastSeenText, renderAvatar, formatTime, dayLabel, sameDay } from './lib/render.js';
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
  react: (chat, id, emoji) => window.api_React(chat, id, emoji),
  edit: (chat, id, text) => window.api_Edit(chat, id, text),
  revoke: (chat, id) => window.api_Revoke(chat, id),
  vote: (chat, id, options) => window.api_Vote(chat, id, options),
  watch: chat => window.api_Watch(chat),
  typing: (chat, on) => window.api_Typing(chat, on),
  openLocation: (chat, id) => window.api_OpenLocation(chat, id),
  forward: (from, id, to) => window.api_Forward(from, id, to),
};

// names resolves a JID to a display name from what the page knows.
function names(jid) {
  if (!jid) return '';
  const c = state.chats.get(jid);
  if (c && c.name) return c.name;
  for (const m of state.msgs) {
    if (m.sender !== jid) continue;
    if (m.fromMe) return 'You';
    if (m.senderName) return m.senderName;
  }
  return '';
}

const avatarURL = (jid, big) => `avatar?jid=${encodeURIComponent(jid)}${big ? '&big=1' : ''}`;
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

function setConn(s, text) {
  $('conn').textContent = s === 'online' ? '' : s === 'stuck' ? text : s === 'offline' ? 'Offline: reconnecting…' : 'Connecting…';
  $('conn').classList.toggle('stuck', s === 'stuck');
}

// ---------- chat list ----------

// kept by reference: it moves in and out of the chat list
const searchResults = document.getElementById('search-results');
searchResults.remove();

function sortedChats() {
  return [...state.chats.values()].sort((a, b) => (b.pinned - a.pinned) || (b.lastTS - a.lastTS));
}

let showArchived = false;

function renderChatList() {
  const q = $('search').value.trim().toLowerCase();
  const list = $('chat-list');
  const now = Date.now();
  const frag = document.createDocumentFragment();
  let shown = 0;
  const archived = [...state.chats.values()].filter(c => c.archived);
  if (showArchived || archived.length) {
    const head = document.createElement('div');
    head.className = 'archived-row';
    const unread = archived.filter(c => c.unread > 0).length;
    head.textContent = showArchived ? '← Back to chats' : `🗄 Archived${unread ? ` · ${unread}` : ''}`;
    head.onclick = () => { showArchived = !showArchived; listLimit = 40; renderChatList(); list.scrollTop = 0; };
    frag.appendChild(head);
  }
  for (const c of sortedChats()) {
    if (!q && !!c.archived !== showArchived) continue;
    if (q && !displayName(c).toLowerCase().includes(q)) continue;
    if (++shown > listLimit) break; // more rows come as the list scrolls
    const row = renderChatRow(document, c, now, typingLabel(c.jid, c.isGroup), avatarURL);
    if (c.jid === state.open) row.classList.add('selected');
    frag.appendChild(row);
  }
  list.replaceChildren(frag);
  if (q) list.append(searchResults);
}

// Only the top of the chat list is built; scrolling near the end grows it.
// Keeps the page (and the profile pictures it holds) small.
let listLimit = 40;
$('chat-list').addEventListener('scroll', () => {
  const l = $('chat-list');
  if (l.scrollTop + l.clientHeight > l.scrollHeight - 200 && l.children.length >= listLimit) {
    listLimit += 40;
    renderChatList();
  }
}, { passive: true });

// Typing in the main search also looks for messages in every chat.
let globalTimer = 0;
async function searchAllChats() {
  const q = $('search').value.trim();
  searchResults.replaceChildren();
  if (q.length < 2) return;
  const found = await window.api_Search('', q) || [];
  if ($('search').value.trim() !== q) return;
  const now = Date.now();
  const rows = [];
  if (found.length) {
    const h = document.createElement('div');
    h.className = 'list-title';
    h.textContent = 'Messages';
    rows.push(h);
  }
  for (const m of found) {
    const c = state.chats.get(m.chat);
    const r = document.createElement('div');
    r.className = 'find-row';
    const meta = document.createElement('div');
    meta.className = 'find-meta';
    meta.dir = 'auto';
    meta.textContent = `${c ? displayName(c) : m.chat.split('@')[0]} · ${formatTime(m.ts, now)}`;
    const t = document.createElement('div');
    t.className = 'find-text';
    t.dir = 'auto';
    t.textContent = (m.fromMe ? 'You: ' : '') + m.text;
    r.append(meta, t);
    r.onclick = async () => { await openChat(m.chat); jumpTo(m.id); };
    rows.push(r);
  }
  searchResults.replaceChildren(...rows);
}

$('search').addEventListener('input', () => {
  renderChatList();
  clearTimeout(globalTimer);
  globalTimer = setTimeout(searchAllChats, 300);
});

$('chat-list').addEventListener('contextmenu', e => {
  const row = e.target.closest('.chat-row');
  const c = row && state.chats.get(row.dataset.jid);
  if (!c) return;
  e.preventDefault();
  const act = a => () => window.api_ChatAction(c.jid, a);
  showMenu([
    [c.archived ? 'Unarchive chat' : 'Archive chat', act(c.archived ? 'unarchive' : 'archive')],
    [c.muted ? 'Unmute notifications' : 'Mute notifications', act(c.muted ? 'unmute' : 'mute')],
    [c.pinned ? 'Unpin chat' : 'Pin chat', act(c.pinned ? 'unpin' : 'pin')],
    c.unread > 0 ? ['Mark as read', () => api.markRead(c.jid)] : ['Mark as unread', act('unread')],
  ], e.clientX, e.clientY);
});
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
    const m = state.msgs[i], prev = state.msgs[i - 1];
    const newDay = !prev || !sameDay(prev.ts, m.ts);
    const showAvatar = newDay || prev.fromMe || prev.sender !== m.sender;
    const day = newDay ? dayLabel(m.ts, now) : '';
    const el = renderMessage(document, m, { isGroup: chat.isGroup, now, mediaURL, names, avatarURL, showAvatar, day });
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
  if (state.open !== jid) { closeFind(); cancelCompose(); stopRecording(false); if (myTyping.chat) stopMyTyping(); }
  state.open = jid;
  state.msgs = [];
  state.heights = [];
  state.noMoreOlder = false;
  state.pinned = true;
  const chat = state.chats.get(jid);
  $('conv-name').textContent = chat ? displayName(chat) : jid;
  $('conv-avatar').replaceChildren(renderAvatar(document, jid, chat ? displayName(chat) : jid, avatarURL(jid), 38));
  if (!$('info').hidden) openInfo(jid);
  renderHeaderSub();
  if (chat && !chat.isGroup) api.watch(jid);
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
    case 'jump': jumpTo(target.dataset.target); break;
    case 'map': api.openLocation(m.chat, m.id); break;
    case 'url': window.api_OpenURL(target.dataset.url); break;
    case 'profile': openInfo(target.dataset.jid); break;
    case 'more': { const r = target.getBoundingClientRect(); openMenu(m, r.left, r.bottom + 2); break; }
    case 'vote': {
      let max = 0;
      try { max = JSON.parse(m.extra).max || 0; } catch {}
      const mine = new Set(((m.votes || []).find(v => v.fromMe) || {}).options || []);
      const o = target.dataset.option;
      if (mine.has(o)) mine.delete(o);
      else { if (max === 1) mine.clear(); mine.add(o); }
      api.vote(m.chat, m.id, [...mine]);
      break;
    }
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
// no profile picture (404): show the initials underneath instead
document.addEventListener('error', e => {
  if (e.target.tagName === 'IMG' && e.target.parentElement?.classList.contains('avatar')) e.target.classList.add('failed');
}, true);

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

// jumpTo scrolls to a message, loading older pages (up to ~40) to reach it.
async function jumpTo(id) {
  const jid = state.open;
  for (let n = 0; n < 40 && !state.msgs.some(m => m.id === id) && !state.noMoreOlder; n++) {
    await loadOlder();
    if (state.open !== jid) return;
  }
  const i = state.msgs.findIndex(m => m.id === id);
  if (i < 0) { showToast('That message is further back in the chat'); return; }
  state.pinned = false;
  box.scrollTop = sumRange(state.heights, 0, i) + $('pad-top').offsetTop - 40;
  renderRows();
  requestAnimationFrame(() => {
    const row = $('rows').querySelector(`.msg[data-id="${CSS.escape(id)}"]`);
    if (row) { row.classList.add('flash'); setTimeout(() => row.classList.remove('flash'), 1200); }
  });
}

// ---------- message menu (right click) ----------

const QUICK = ['👍', '❤️', '😂', '😮', '😢', '🙏'];
const EDIT_WINDOW = 15 * 60;
const REVOKE_WINDOW = 60 * 60 * 60; // WhatsApp allows about two and a half days

function closeMenu() { $('menu').hidden = true; $('menu').replaceChildren(); }

function openMenu(m, x, y) {
  const menu = $('menu');
  const items = [];
  const mineNow = (m.reactions || []).find(r => r.fromMe);
  if (!m.revoked) {
    const row = document.createElement('div');
    row.className = 'menu-emojis';
    for (const e of QUICK) {
      const b = document.createElement('button');
      b.textContent = e;
      if (mineNow && mineNow.emoji === e) b.className = 'mine';
      b.onclick = () => { closeMenu(); api.react(m.chat, m.id, mineNow && mineNow.emoji === e ? '' : e); };
      row.append(b);
    }
    items.push(row);
    items.push(['Reply', () => startReply(m)]);
    if (!['poll', 'location', 'contact', 'unsupported'].includes(m.kind)) items.push(['Forward', () => openPicker(m)]);
    if (m.text) items.push(['Copy', () => navigator.clipboard.writeText(m.text)]);
    if (['image', 'video', 'document', 'audio', 'ptt'].includes(m.kind)) items.push(['Open file', () => api.openMedia(m.chat, m.id)]);
    if (m.fromMe && m.kind === 'text' && Date.now() / 1000 - m.ts < EDIT_WINDOW) items.push(['Edit', () => startEdit(m)]);
    if (m.fromMe && Date.now() / 1000 - m.ts < REVOKE_WINDOW) items.push(['Delete for everyone', () => { if (confirm('Delete this message for everyone?')) api.revoke(m.chat, m.id); }]);
  }
  items.push(['Delete for me', () => { if (confirm('Delete this message for you?')) window.api_DeleteForMe(m.chat, m.id); }]);
  showMenu(items, x, y);
}

function showMenu(items, x, y) {
  const menu = $('menu');
  if (!items.length) return;
  menu.replaceChildren(...items.map(it => {
    if (!Array.isArray(it)) return it;
    const b = document.createElement('button');
    b.className = 'menu-item';
    b.textContent = it[0];
    b.onclick = () => { closeMenu(); it[1](); };
    return b;
  }));
  menu.hidden = false;
  const r = menu.getBoundingClientRect();
  menu.style.left = Math.min(x, innerWidth - r.width - 8) + 'px';
  menu.style.top = Math.min(y, innerHeight - r.height - 8) + 'px';
}

$('rows').addEventListener('contextmenu', e => {
  const m = msgOf(e.target);
  if (!m) return;
  e.preventDefault();
  openMenu(m, e.clientX, e.clientY);
});
document.addEventListener('mousedown', e => { if (!$('menu').hidden && !$('menu').contains(e.target)) closeMenu(); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') { closeMenu(); cancelCompose(); closePicker(); } });
box.addEventListener('scroll', closeMenu, { passive: true });

// reply / edit bar above the composer
const compose = { replyTo: null, editing: null };

function setBar(label, text) {
  $('bar-label').textContent = label;
  $('bar-text').textContent = text;
  $('compose-bar').hidden = false;
  input.focus();
}
function startReply(m) {
  compose.editing = null;
  compose.replyTo = m;
  setBar('Replying to ' + (m.fromMe ? 'You' : (m.senderName || names(m.sender) || '')), m.text || previewOf(m));
}
function startEdit(m) {
  compose.replyTo = null;
  compose.editing = m;
  input.value = m.text;
  autoGrow();
  setBar('Editing', m.text);
}
function cancelCompose() {
  if (compose.editing) { input.value = ''; autoGrow(); }
  compose.replyTo = compose.editing = null;
  $('compose-bar').hidden = true;
}
$('bar-close').addEventListener('click', cancelCompose);

function previewOf(m) {
  return { image: '📷 Photo', video: '🎥 Video', ptt: '🎤 Voice message', audio: '🎵 Audio', sticker: 'Sticker', document: '📄 File' }[m.kind] || '';
}

// ---------- composer ----------

const input = $('input');
function autoGrow() {
  input.style.height = 'auto';
  input.style.height = Math.min(input.scrollHeight, 140) + 'px';
}
input.addEventListener('input', () => { autoGrow(); if (input.value) noteMyTyping(); });
input.addEventListener('keydown', e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    $('composer').requestSubmit();
  }
});
$('composer').addEventListener('submit', async e => {
  e.preventDefault();
  if (stopRecording(true)) return;
  const text = input.value;
  if (!text.trim() || !state.open) return;
  stopMyTyping();
  const { replyTo, editing } = compose;
  input.value = '';
  autoGrow();
  compose.replyTo = compose.editing = null;
  $('compose-bar').hidden = true;
  try {
    if (editing) { await api.edit(editing.chat, editing.id, text); return; }
    // returns at once; the message arrives as a "msg" event (pending), then
    // "status" events (sent / read, or -1 = not sent)
    await api.send(state.open, text, replyTo ? replyTo.id : '');
  } catch (err) {
    input.value = text; // give the text back so nothing is lost
    autoGrow();
    alert('Could not send: ' + err);
  }
});

// ---------- sending files: 📎, drag and drop, paste ----------

// sendFiles posts each file's raw bytes to the local server, which streams
// it to disk and sends it. The text in the box becomes the caption of a
// single file.
async function sendFiles(files) {
  if (!state.open || !files.length) return;
  let caption = '';
  if (files.length === 1 && input.value.trim()) {
    caption = input.value.trim();
    input.value = '';
    autoGrow();
  }
  for (const f of files) {
    if (f.size > 100 * 1024 * 1024) { showToast(`${f.name} is larger than 100 MB`); continue; }
    const name = f.name || 'pasted.png';
    const url = `upload?chat=${encodeURIComponent(state.open)}&name=${encodeURIComponent(name)}&caption=${encodeURIComponent(caption)}`;
    try {
      const r = await fetch(url, { method: 'POST', body: f });
      if (!r.ok) showToast(`Could not send ${name}: ${await r.text()}`);
    } catch (e) {
      showToast(`Could not send ${name}`);
    }
    caption = '';
  }
}

$('attach').addEventListener('click', () => $('file').click());
$('file').addEventListener('change', () => {
  sendFiles([...$('file').files]);
  $('file').value = '';
});

let dragDepth = 0;
const conv = $('conversation');
conv.addEventListener('dragenter', e => {
  if (!state.open || !e.dataTransfer.types.includes('Files')) return;
  e.preventDefault();
  dragDepth++;
  $('drop').hidden = false;
});
conv.addEventListener('dragover', e => { if (state.open && e.dataTransfer.types.includes('Files')) e.preventDefault(); });
conv.addEventListener('dragleave', () => { if (--dragDepth <= 0) { dragDepth = 0; $('drop').hidden = true; } });
conv.addEventListener('drop', e => {
  e.preventDefault();
  dragDepth = 0;
  $('drop').hidden = true;
  sendFiles([...e.dataTransfer.files]);
});
// a file dropped anywhere else must not make the WebView navigate to it
window.addEventListener('dragover', e => e.preventDefault());
window.addEventListener('drop', e => e.preventDefault());

input.addEventListener('paste', e => {
  const files = [...(e.clipboardData?.files || [])];
  if (!files.length) return;
  e.preventDefault();
  sendFiles(files);
});

// ---------- search in chat ----------

let findTimer = 0;
function openFind() {
  if (!state.open) return;
  $('find').hidden = false;
  $('find-input').focus();
  $('find-input').select();
}
function closeFind() { $('find').hidden = true; $('find-results').replaceChildren(); $('find-input').value = ''; }

async function runFind() {
  const q = $('find-input').value.trim();
  const jid = state.open;
  if (!q) { $('find-results').replaceChildren(); return; }
  const found = await window.api_Search(jid, q) || [];
  if (state.open !== jid || $('find-input').value.trim() !== q) return;
  const now = Date.now();
  const rows = found.map(m => {
    const r = document.createElement('div');
    r.className = 'find-row';
    const meta = document.createElement('div');
    meta.className = 'find-meta';
    meta.textContent = `${m.fromMe ? 'You' : (m.senderName || names(m.sender) || '')} · ${formatTime(m.ts, now)}`;
    const t = document.createElement('div');
    t.className = 'find-text';
    t.dir = 'auto';
    t.textContent = m.text;
    r.append(meta, t);
    r.onclick = () => { closeFind(); jumpTo(m.id); };
    return r;
  });
  if (!rows.length) {
    const none = document.createElement('div');
    none.className = 'find-meta find-row';
    none.textContent = 'No messages found';
    rows.push(none);
  }
  $('find-results').replaceChildren(...rows);
}

$('find-input').addEventListener('input', () => { clearTimeout(findTimer); findTimer = setTimeout(runFind, 200); });
$('find-input').addEventListener('keydown', e => { if (e.key === 'Escape') closeFind(); });
$('search-btn').addEventListener('click', e => { e.stopPropagation(); if ($('find').hidden) openFind(); else closeFind(); });
document.addEventListener('keydown', e => {
  if (e.ctrlKey && e.key.toLowerCase() === 'f') { e.preventDefault(); openFind(); }
});

// ---------- info screen (contact / group) ----------

let infoFor = null, infoName = '';
function openInfo(jid) {
  if (!jid || jid === 'me') return;
  infoFor = jid;
  const c = state.chats.get(jid);
  const name = c ? displayName(c) : (names(jid) || '+' + jid.split('@')[0]);
  infoName = name;
  $('info-title').textContent = jid.endsWith('@g.us') ? 'Group info' : 'Contact info';
  renderInfo({ jid, name, isGroup: jid.endsWith('@g.us') }, true);
  $('info').hidden = false;
  window.api_ChatInfo(jid);
}

function infoLine(cls, text) {
  const d = document.createElement('div');
  d.className = cls;
  d.dir = 'auto';
  d.textContent = text;
  return d;
}

function renderInfo(info, loading) {
  const body = [];
  const top = document.createElement('div');
  top.className = 'info-top';
  const av = renderAvatar(document, info.jid, info.name, avatarURL(info.jid, true), 160);
  av.dataset.action = 'avatar-big';
  top.append(av, infoLine('info-name', info.name || ''));
  if (info.phone) top.append(infoLine('info-phone', info.phone));
  if (info.isGroup && info.members) top.append(infoLine('info-phone', `Group · ${info.members.length} participants`));
  body.push(top);
  if (info.about) {
    const sec = document.createElement('div');
    sec.className = 'info-section';
    sec.append(infoLine('info-label', info.isGroup ? 'Description' : 'About'), infoLine('info-about', info.about));
    if (info.created) sec.append(infoLine('info-label', 'Created ' + formatTime(info.created, Date.now())));
    body.push(sec);
  }
  if (!info.isGroup && state.chats.has(info.jid) && info.jid !== state.open) {
    const b = document.createElement('button');
    b.className = 'info-action';
    b.textContent = '💬 Message';
    b.onclick = () => { openChat(info.jid); };
    body.push(b);
  }
  if (info.members) {
    const sec = document.createElement('div');
    sec.className = 'info-section';
    sec.append(infoLine('info-label', `${info.members.length} participants`));
    for (const m of info.members) {
      const row = document.createElement('div');
      row.className = 'member';
      if (!m.me) { row.dataset.action = 'profile'; row.dataset.jid = m.jid; }
      const a = renderAvatar(document, m.jid, m.name, m.me ? '' : avatarURL(m.jid), 36);
      delete a.dataset.action;
      row.append(a, infoLine('member-name', m.name || '+' + m.jid.split('@')[0]));
      if (m.admin) row.append(infoLine('member-admin', 'Admin'));
      sec.append(row);
    }
    body.push(sec);
  }
  if (loading) body.push(infoLine('info-label', 'Loading…'));
  $('info-body').replaceChildren(...body);
}

$('info-body').addEventListener('click', e => {
  const t = e.target.closest('[data-action]');
  if (!t) return;
  if (t.dataset.action === 'profile') openInfo(t.dataset.jid);
  if (t.dataset.action === 'avatar-big' && t.querySelector('img')?.naturalWidth) openViewer(avatarURL(t.dataset.jid, true));
});
$('info-close').addEventListener('click', () => { $('info').hidden = true; infoFor = null; });
$('conv-header').addEventListener('click', () => { if (state.open) openInfo(state.open); });

// ---------- forward: pick a chat ----------

let forwarding = null;
function renderPicker() {
  const q = $('picker-search').value.trim().toLowerCase();
  const now = Date.now();
  const frag = document.createDocumentFragment();
  for (const c of sortedChats()) {
    if (c.archived || (q && !displayName(c).toLowerCase().includes(q))) continue;
    frag.appendChild(renderChatRow(document, { ...c, unread: 0 }, now));
  }
  $('picker-list').replaceChildren(frag);
}
function openPicker(m) {
  forwarding = m;
  $('picker-search').value = '';
  renderPicker();
  $('picker').hidden = false;
  $('picker-search').focus();
}
function closePicker() { $('picker').hidden = true; forwarding = null; }
$('picker-search').addEventListener('input', renderPicker);
$('picker-close').addEventListener('click', closePicker);
$('picker').addEventListener('mousedown', e => { if (e.target === $('picker')) closePicker(); });
$('picker-list').addEventListener('click', e => {
  const row = e.target.closest('.chat-row');
  if (!row || !forwarding) return;
  const m = forwarding;
  const to = state.chats.get(row.dataset.jid);
  closePicker();
  api.forward(m.chat, m.id, row.dataset.jid);
  showToast('Forwarded to ' + (to ? displayName(to) : 'chat'));
});

// ---------- emoji picker ----------

const EMOJI = ('😀 😃 😄 😁 😆 😅 😂 🤣 😊 😇 🙂 😉 😌 😍 🥰 😘 😗 😋 😛 😜 🤪 😝 🤗 🤭 🤫 🤔 🤐 😐 😑 😶 😏 😒 🙄 😬 😮‍💨 ' +
  '😔 😪 😴 😷 🤒 🤕 🤢 🥵 🥶 😵 🤯 🥳 😎 🤓 🧐 😕 😟 🙁 😮 😯 😲 😳 🥺 😦 😧 😨 😰 😥 😢 😭 😱 😖 😣 😞 😓 😩 😫 😤 😡 😠 🤬 ' +
  '👍 👎 👌 ✌️ 🤞 🤟 🤙 👋 👏 🙌 🙏 💪 👀 🫶 ❤️ 🧡 💛 💚 💙 💜 🖤 🤍 💔 💯 🔥 ✨ ⭐ 🎉 🎊 🎁 🎂 ☕ 🍕 🍔 🍟 🍫 ' +
  '⚽ 🏀 🚗 ✈️ 🏠 📷 📱 💻 ⏰ 📌 ✅ ❌ ❗ ❓ 💤 🙈 🙉 🙊 🐶 🐱 🌹 🌸 🌞 🌙 🌈 ☀️ 🌧️ ❄️').split(' ');

function recentEmoji() {
  try { return JSON.parse(localStorage.getItem('recentEmoji') || '[]'); } catch { return []; }
}

function insertEmoji(e) {
  const at = input.selectionStart ?? input.value.length;
  input.value = input.value.slice(0, at) + e + input.value.slice(input.selectionEnd ?? at);
  input.selectionStart = input.selectionEnd = at + e.length;
  autoGrow();
  input.focus();
  const recent = [e, ...recentEmoji().filter(x => x !== e)].slice(0, 16);
  localStorage.setItem('recentEmoji', JSON.stringify(recent));
}

function openEmojiPanel() {
  const panel = $('emoji-panel');
  const recent = recentEmoji();
  const section = (title, list) => {
    const h = document.createElement('div');
    h.className = 'emoji-title';
    h.textContent = title;
    const grid = document.createElement('div');
    grid.className = 'emoji-grid';
    for (const e of list) {
      const b = document.createElement('button');
      b.type = 'button';
      b.textContent = e;
      b.onclick = () => insertEmoji(e);
      grid.append(b);
    }
    return [h, grid];
  };
  panel.replaceChildren(...(recent.length ? section('Recent', recent) : []), ...section('Smileys and more', EMOJI));
  const r = $('emoji-btn').getBoundingClientRect();
  panel.style.left = r.left + 'px';
  panel.style.bottom = (innerHeight - r.top + 6) + 'px';
  panel.hidden = false;
}

$('emoji-btn').addEventListener('click', e => {
  e.stopPropagation();
  if ($('emoji-panel').hidden) openEmojiPanel(); else $('emoji-panel').hidden = true;
});
document.addEventListener('mousedown', e => {
  if (!$('emoji-panel').hidden && !$('emoji-panel').contains(e.target) && e.target !== $('emoji-btn')) $('emoji-panel').hidden = true;
});

// ---------- typing and presence ----------

const typingBy = new Map();   // chat -> { state, sender, until }
const presenceOf = new Map(); // jid -> { online, lastSeen }

function typingLabel(chat, isGroup) {
  const t = typingBy.get(chat);
  if (!t || t.until < Date.now() || t.state === 'paused') return '';
  const what = t.state === 'recording' ? 'recording audio…' : 'typing…';
  if (!isGroup) return what;
  const who = names(t.sender) || '';
  return who ? `${who} is ${what}` : what;
}

function renderHeaderSub() {
  const c = state.chats.get(state.open);
  if (!c) { $('conv-sub').textContent = ''; return; }
  const typing = typingLabel(c.jid, c.isGroup);
  const p = presenceOf.get(c.jid);
  $('conv-sub').textContent = typing || (c.isGroup ? '' : p ? (p.online ? 'online' : lastSeenText(p.lastSeen, Date.now())) : '');
  $('conv-sub').classList.toggle('typing', !!typing);
}

setInterval(() => { // expire stale typing marks (WhatsApp stops after ~25s)
  let changed = false;
  for (const [k, t] of typingBy) if (t.until < Date.now()) { typingBy.delete(k); changed = true; }
  if (changed) { renderChatList(); renderHeaderSub(); }
}, 2000);

// my own typing: tell the chat at most every 8s while keys come, stop after 5s idle
let myTyping = { chat: null, sentAt: 0, idle: 0 };
function noteMyTyping() {
  if (!state.open) return;
  const now = Date.now();
  if (myTyping.chat !== state.open || now - myTyping.sentAt > 8000) {
    myTyping = { chat: state.open, sentAt: now, idle: myTyping.idle };
    api.typing(state.open, true);
  }
  clearTimeout(myTyping.idle);
  myTyping.idle = setTimeout(stopMyTyping, 5000);
}
function stopMyTyping() {
  clearTimeout(myTyping.idle);
  if (myTyping.chat) api.typing(myTyping.chat, false);
  myTyping = { chat: null, sentAt: 0, idle: 0 };
}

// ---------- voice notes ----------

const rec = { recorder: null, chunks: [], started: 0, timer: 0, send: false };

function setRecording(on) {
  $('recbar').hidden = !on;
  $('emoji-btn').hidden = on;
  $('input').hidden = on;
  $('attach').hidden = on;
  $('mic').hidden = on;
}

async function startRecording() {
  if (rec.recorder || !state.open) return;
  let stream;
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } });
  } catch (e) {
    showToast('No microphone access');
    return;
  }
  const chat = state.open;
  const r = new MediaRecorder(stream, { mimeType: 'audio/webm;codecs=opus', audioBitsPerSecond: 32000 });
  rec.recorder = r;
  rec.chunks = [];
  rec.send = false;
  rec.started = Date.now();
  r.ondataavailable = e => { if (e.data.size) rec.chunks.push(e.data); };
  r.onstop = async () => {
    stream.getTracks().forEach(t => t.stop());
    clearInterval(rec.timer);
    setRecording(false);
    const blob = new Blob(rec.chunks, { type: 'audio/webm' });
    rec.recorder = null;
    rec.chunks = [];
    if (!rec.send || Date.now() - rec.started < 800) return; // cancelled or a slip of the finger
    try {
      const res = await fetch(`upload?voice=1&chat=${encodeURIComponent(chat)}&name=voice.webm`, { method: 'POST', body: blob });
      if (!res.ok) showToast('Could not send the voice message');
    } catch { showToast('Could not send the voice message'); }
  };
  r.start(1000);
  setRecording(true);
  $('rec-time').textContent = '0:00';
  rec.timer = setInterval(() => {
    const s = Math.floor((Date.now() - rec.started) / 1000);
    $('rec-time').textContent = `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  }, 250);
}

function stopRecording(send) {
  if (!rec.recorder) return false;
  rec.send = send;
  rec.recorder.stop();
  return true;
}

$('mic').addEventListener('click', startRecording);
$('rec-cancel').addEventListener('click', () => stopRecording(false));

// ---------- events from Go ----------

const handlers = {
  qr: p => showQR(p.code, p.img),
  paired: () => { clearTimeout(qrWaitTimer); showMain(); reloadChats(); },
  loggedOut: () => { state.open = null; state.chats.clear(); showQR(null, ''); },
  conn: p => setConn(p.state, p.text),
  chats: () => reloadChats(),
  chat: c => {
    state.chats.set(c.jid, c);
    renderChatList();
    if (c.jid === state.open) markReadIfVisible();
  },
  msg: m => {
    if (!m.fromMe && typingBy.has(m.chat)) { typingBy.delete(m.chat); renderChatList(); if (m.chat === state.open) renderHeaderSub(); }
    if (m.chat !== state.open) return;
    upsertOpenMessage(m);
    if (!m.fromMe) markReadIfVisible();
  },
  status: p => {
    if (p.chat !== state.open) return;
    const m = state.msgs.find(x => x.id === p.id);
    if (m && m.status !== p.status) { m.status = p.status; renderRows(); }
  },
  removed: p => {
    if (p.chat !== state.open) return;
    const i = state.msgs.findIndex(x => x.id === p.id);
    if (i >= 0) { state.msgs.splice(i, 1); state.heights.splice(i, 1); renderRows(); }
  },
  toast: p => showToast(p.text),
  info: p => { if (p.jid === infoFor) renderInfo({ ...p, name: p.name || infoName }, false); },
  typing: p => {
    typingBy.set(p.chat, { state: p.state, sender: p.sender, until: Date.now() + 25000 });
    renderChatList();
    if (p.chat === state.open) renderHeaderSub();
  },
  presence: p => {
    presenceOf.set(p.jid, { online: p.online, lastSeen: p.lastSeen });
    if (p.jid === state.open) renderHeaderSub();
  },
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
  setConn(s.conn, s.connText);
  if (s.paired) {
    showMain();
    await reloadChats();
  } else {
    showQR(s.qrImg ? s.qr : null, s.qrImg);
  }
  if (window.ready) window.ready();
}
start();
