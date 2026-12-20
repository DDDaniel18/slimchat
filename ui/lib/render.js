// Pure DOM builders. User text only ever goes through textContent (never
// innerHTML), and every element showing user text gets dir="auto" so Hebrew,
// English and mixed lines each pick their own direction.

const pad = n => String(n).padStart(2, '0');

// formatTime: HH:MM for today, DD/MM otherwise. ts in seconds, now in ms.
export function formatTime(ts, now) {
  const d = new Date(ts * 1000);
  const n = new Date(now);
  if (d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate()) {
    return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)}`;
}

function el(doc, tag, cls, text, rtl) {
  const e = doc.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  if (rtl) e.dir = 'auto';
  return e;
}

// hue picks a stable colour for a JID's initials.
function hue(s) {
  let h = 0;
  for (const ch of s) h = (h * 31 + ch.codePointAt(0)) % 360;
  return h;
}

// renderAvatar: the person's initial on a coloured circle, with their
// picture loaded lazily on top (hidden by CSS if there is none).
export function renderAvatar(doc, jid, name, url, size) {
  const a = el(doc, 'div', 'avatar');
  a.style.width = a.style.height = size + 'px';
  a.style.background = `hsl(${hue(jid || '')}, 45%, 45%)`;
  a.dataset.action = 'profile';
  a.dataset.jid = jid;
  const initial = [...(name || '').replace(/^[+\s]+/, '')][0] || '?';
  a.append(el(doc, 'span', 'avatar-initial', initial.toUpperCase()));
  if (url) {
    const img = el(doc, 'img');
    img.loading = 'lazy';
    img.alt = '';
    img.src = url;
    a.append(img);
  }
  return a;
}

export function displayName(chat) {
  if (chat.name) return chat.name;
  const user = chat.jid.split('@')[0];
  return chat.jid.endsWith('@s.whatsapp.net') ? '+' + user : user;
}

// lastSeenText: "last seen today at 14:02" / "last seen 03/12 at 09:15".
export function lastSeenText(ts, now) {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  const t = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const day = formatTime(ts, now);
  return day === t ? `last seen today at ${t}` : `last seen ${day} at ${t}`;
}

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

// dayLabel names the day of ts as WhatsApp's date chips do.
export function dayLabel(ts, now) {
  const d = new Date(ts * 1000);
  const start = new Date(now); start.setHours(0, 0, 0, 0);
  const day = new Date(d); day.setHours(0, 0, 0, 0);
  const diff = Math.round((start - day) / 86400000);
  if (diff === 0) return 'Today';
  if (diff === 1) return 'Yesterday';
  if (diff > 1 && diff < 7) return DAYS[d.getDay()];
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)}/${d.getFullYear()}`;
}

// sameDay: whether two unix times fall on the same local day.
export function sameDay(a, b) {
  return new Date(a * 1000).toDateString() === new Date(b * 1000).toDateString();
}

export function renderChatRow(doc, chat, now, typing = '', avatarURL) {
  const row = el(doc, 'div', 'chat-row');
  row.dataset.jid = chat.jid;
  if (avatarURL) {
    const av = renderAvatar(doc, chat.jid, displayName(chat), avatarURL(chat.jid), 44);
    delete av.dataset.action; // the row itself opens the chat
    row.append(av);
  }
  const top = el(doc, 'div', 'row-top');
  top.append(el(doc, 'div', 'name', displayName(chat), true),
             el(doc, 'span', 'time', chat.lastTS ? formatTime(chat.lastTS, now) : ''));
  const bottom = el(doc, 'div', 'row-bottom');
  if (typing) bottom.append(el(doc, 'div', 'preview typing', typing));
  else bottom.append(el(doc, 'div', 'preview', chat.lastPreview || '', true));
  if (chat.muted) bottom.append(el(doc, 'span', 'icon-muted', '🔇'));
  if (chat.pinned) bottom.append(el(doc, 'span', 'icon-pinned', '📌'));
  if (chat.unread > 0) {
    const b = el(doc, 'span', 'badge', String(chat.unread));
    if (chat.muted) b.classList.add('quiet');
    bottom.append(b);
  }
  const body = el(doc, 'div', 'row-body');
  body.append(top, bottom);
  row.append(body);
  return row;
}

const TICKS = { [-1]: ['tick-failed', '⚠ not sent'], 1: ['tick-sent', '✓'], 2: ['tick-delivered', '✓✓'], 3: ['tick-read', '✓✓'] };

const TOKEN = /(https?:\/\/[^\s<>"]+[^\s<>".,;:!?)\]'])|@(\d{5,20})/g;

// renderText fills el with the message text as text nodes, turning
// @mentions into names and links into clickable spans. Nothing is ever
// parsed as HTML.
function renderText(doc, node, text, mentions) {
  let last = 0;
  for (const m of text.matchAll(TOKEN)) {
    if (m[2] && !mentions[m[2]]) continue;
    if (m.index > last) node.appendChild(doc.createTextNode(text.slice(last, m.index)));
    if (m[1]) {
      const a = el(doc, 'span', 'link', m[1]);
      a.dataset.action = 'url';
      a.dataset.url = m[1];
      node.appendChild(a);
    } else {
      node.appendChild(el(doc, 'span', 'mention', '@' + mentions[m[2]]));
    }
    last = m.index + m[0].length;
  }
  if (last === 0) { node.textContent = text; return; }
  if (last < text.length) node.appendChild(doc.createTextNode(text.slice(last)));
}

function extraOf(msg) {
  try { return JSON.parse(msg.extra || '{}') || {}; } catch { return {}; }
}

// fit scales w x h into maxW x maxH keeping the aspect ratio (never enlarges).
export function fit(w, h, maxW, maxH) {
  if (!w || !h) return [maxW, Math.round(maxW * 0.75)];
  const s = Math.min(maxW / w, maxH / h, 1);
  return [Math.round(w * s), Math.round(h * s)];
}

export function formatDuration(secs) {
  secs = Math.max(0, Math.round(secs || 0));
  return `${Math.floor(secs / 60)}:${pad(secs % 60)}`;
}

export function formatSize(bytes) {
  if (!bytes) return '';
  if (bytes < 1024) return bytes + ' B';
  if (bytes < 1024 * 1024) return Math.round(bytes / 1024) + ' KB';
  return (bytes / 1024 / 1024).toFixed(1) + ' MB';
}

const MEDIA_KINDS = new Set(['image', 'video', 'sticker', 'ptt', 'audio', 'document', 'poll', 'location', 'contact']);

// renderMedia builds the media part of a message. The full file is only
// fetched by the browser when an element with src is on screen (images are
// lazy; audio has preload none; video waits for a click).
function renderMedia(doc, msg, x, mediaURL) {
  const url = mediaURL(msg);
  switch (msg.kind) {
    case 'image': {
      const [w, h] = fit(x.w, x.h, 300, 360);
      const box = el(doc, 'div', 'media media-image');
      box.style.width = w + 'px';
      box.style.height = h + 'px';
      box.style.aspectRatio = `${w} / ${h}`; // lets CSS shrink it in a narrow pane
      if (x.thumb) box.style.backgroundImage = `url("${x.thumb}")`;
      box.dataset.action = 'view';
      const img = el(doc, 'img');
      img.loading = 'lazy';
      img.alt = '';
      img.src = url;
      box.append(img);
      return box;
    }
    case 'sticker': {
      const img = el(doc, 'img', 'media-sticker');
      img.loading = 'lazy';
      img.alt = 'sticker';
      img.width = 160;
      img.height = 160;
      img.src = url;
      return img;
    }
    case 'video': {
      const [w, h] = fit(x.w, x.h, 300, 360);
      const box = el(doc, 'div', 'media media-video');
      box.style.width = w + 'px';
      box.style.height = h + 'px';
      box.style.aspectRatio = `${w} / ${h}`;
      if (x.thumb) box.style.backgroundImage = `url("${x.thumb}")`;
      box.dataset.action = 'play';
      box.dataset.src = url;
      box.append(el(doc, 'span', 'play', '▶'));
      if (x.secs) box.append(el(doc, 'span', 'duration', formatDuration(x.secs)));
      return box;
    }
    case 'ptt':
    case 'audio': {
      const a = el(doc, 'audio', 'media-audio');
      a.controls = true;
      a.preload = 'none';
      a.src = url;
      return a;
    }
    case 'poll': {
      const box = el(doc, 'div', 'media-poll', undefined, true); // lays out by the title's direction
      box.append(el(doc, 'div', 'poll-title', msg.text, true));
      box.append(el(doc, 'div', 'poll-hint', x.max === 1 ? 'Select one' : 'Select one or more'));
      const votes = msg.votes || [];
      const count = o => votes.filter(v => (v.options || []).includes(o)).length;
      const total = Math.max(1, votes.filter(v => (v.options || []).length).length);
      const mine = new Set((votes.find(v => v.fromMe) || {}).options || []);
      for (const o of x.options || []) {
        const row = el(doc, 'div', 'poll-option');
        if (mine.has(o)) row.classList.add('chosen');
        row.dataset.action = 'vote';
        row.dataset.option = o;
        const line = el(doc, 'div', 'poll-line');
        line.append(el(doc, 'span', 'poll-check', mine.has(o) ? '●' : '○'),
                    el(doc, 'span', 'poll-name', o, true),
                    el(doc, 'span', 'poll-count', String(count(o))));
        const bar = el(doc, 'div', 'poll-bar');
        bar.style.width = Math.round(count(o) * 100 / total) + '%';
        row.append(line, bar);
        box.append(row);
      }
      return box;
    }
    case 'location': {
      const box = el(doc, 'div', 'media-location');
      box.dataset.action = 'map';
      if (x.thumb) {
        const img = el(doc, 'img', 'loc-thumb');
        img.src = x.thumb;
        img.alt = '';
        box.append(img);
      } else {
        box.append(el(doc, 'div', 'loc-pin', '📍'));
      }
      const info = el(doc, 'div', 'loc-info');
      info.append(el(doc, 'div', 'loc-name', x.live ? 'Live location' : (x.name || 'Location'), true));
      if (x.address) info.append(el(doc, 'div', 'loc-address', x.address, true));
      box.append(info);
      return box;
    }
    case 'contact': {
      const box = el(doc, 'div', 'media-contact');
      box.append(el(doc, 'span', 'contact-icon', '👤'));
      const info = el(doc, 'div');
      info.append(el(doc, 'div', 'contact-name', x.name || 'Contact', true));
      for (const p of x.phones || []) info.append(el(doc, 'div', 'contact-phone', p));
      box.append(info);
      return box;
    }
    case 'document': {
      const box = el(doc, 'div', 'media-doc');
      box.dataset.action = 'open';
      box.append(el(doc, 'span', 'doc-icon', '📄'));
      const info = el(doc, 'div', 'doc-info');
      info.append(el(doc, 'div', 'doc-name', x.name || 'File', true),
                  el(doc, 'div', 'doc-size', formatSize(x.size)));
      box.append(info);
      return box;
    }
  }
}

function renderReactions(doc, reactions) {
  const counts = new Map();
  const mine = new Set();
  for (const r of reactions) {
    counts.set(r.emoji, (counts.get(r.emoji) || 0) + 1);
    if (r.fromMe) mine.add(r.emoji);
  }
  const box = el(doc, 'div', 'reactions');
  for (const [emoji, n] of counts) {
    const chip = el(doc, 'span', 'reaction', n > 1 ? `${emoji} ${n}` : emoji);
    if (mine.has(emoji)) chip.classList.add('mine');
    box.append(chip);
  }
  return box;
}

export function renderMessage(doc, msg, { isGroup = false, now = Date.now(), mediaURL = () => '', names = () => '', avatarURL, showAvatar = false, day = '' } = {}) {
  const box = el(doc, 'div', 'msg ' + (msg.fromMe ? 'out' : 'in'));
  box.dataset.id = msg.id;
  if (day) {
    box.classList.add('new-day');
    box.append(el(doc, 'div', 'day-chip', day));
  }
  const more = el(doc, 'span', 'msg-more', '˅');
  more.dataset.action = 'more';
  more.title = 'Menu';
  box.append(more);
  if (isGroup && !msg.fromMe && avatarURL) {
    box.classList.add('grouped');
    if (showAvatar) box.append(renderAvatar(doc, msg.sender, msg.senderName || names(msg.sender), avatarURL(msg.sender), 30));
  }
  if (isGroup && !msg.fromMe) box.append(el(doc, 'div', 'sender', msg.senderName || msg.sender.split('@')[0], true));
  if (msg.revoked) {
    box.append(el(doc, 'div', 'text placeholder', '🚫 This message was deleted'));
    const meta = el(doc, 'div', 'meta');
    meta.append(el(doc, 'span', 'time', formatTime(msg.ts, now)));
    box.append(meta);
    return box;
  }
  if (msg.quotedId && msg.quotedText) {
    const q = el(doc, 'div', 'quote');
    q.dataset.action = 'jump';
    q.dataset.target = msg.quotedId;
    const who = names(msg.quotedSender) || (msg.quotedSender ? msg.quotedSender.split('@')[0] : '');
    if (who) q.append(el(doc, 'div', 'quote-name', who, true));
    q.append(el(doc, 'div', 'quote-text', msg.quotedText, true));
    box.append(q);
  }
  if (msg.forwarded) box.append(el(doc, 'div', 'forwarded', '↪ Forwarded'));
  if (MEDIA_KINDS.has(msg.kind)) {
    if (msg.kind === 'sticker') box.classList.add('bare');
    box.append(renderMedia(doc, msg, extraOf(msg), mediaURL));
  }
  if ((msg.text && msg.kind !== 'poll') || !MEDIA_KINDS.has(msg.kind)) {
    const text = el(doc, 'div', 'text', undefined, true);
    if (msg.kind === 'unsupported') { text.classList.add('placeholder'); text.textContent = msg.text; }
    else renderText(doc, text, msg.text || '', msg.kind === 'text' ? (extraOf(msg).mentions || {}) : {});
    box.append(text);
  }
  const meta = el(doc, 'div', 'meta');
  if (msg.edited) meta.append(el(doc, 'span', 'edited', 'edited'));
  meta.append(el(doc, 'span', 'time', formatTime(msg.ts, now)));
  if (msg.fromMe) {
    const [cls, mark] = TICKS[msg.status] || ['tick-pending', '🕓'];
    meta.append(el(doc, 'span', 'tick ' + cls, mark));
  }
  box.append(meta);
  if (msg.reactions && msg.reactions.length) box.append(renderReactions(doc, msg.reactions));
  return box;
}
