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

export function displayName(chat) {
  if (chat.name) return chat.name;
  const user = chat.jid.split('@')[0];
  return chat.jid.endsWith('@s.whatsapp.net') ? '+' + user : user;
}

export function renderChatRow(doc, chat, now) {
  const row = el(doc, 'div', 'chat-row');
  row.dataset.jid = chat.jid;
  const top = el(doc, 'div', 'row-top');
  top.append(el(doc, 'div', 'name', displayName(chat), true),
             el(doc, 'span', 'time', chat.lastTS ? formatTime(chat.lastTS, now) : ''));
  const bottom = el(doc, 'div', 'row-bottom');
  bottom.append(el(doc, 'div', 'preview', chat.lastPreview || '', true));
  if (chat.unread > 0) bottom.append(el(doc, 'span', 'badge', String(chat.unread)));
  row.append(top, bottom);
  return row;
}

const TICKS = { [-1]: ['tick-failed', '⚠ not sent'], 1: ['tick-sent', '✓'], 2: ['tick-delivered', '✓✓'], 3: ['tick-read', '✓✓'] };

export function renderMessage(doc, msg, { isGroup = false, now = Date.now() } = {}) {
  const box = el(doc, 'div', 'msg ' + (msg.fromMe ? 'out' : 'in'));
  box.dataset.id = msg.id;
  if (isGroup && !msg.fromMe) box.append(el(doc, 'div', 'sender', msg.senderName || msg.sender.split('@')[0], true));
  const text = el(doc, 'div', 'text', msg.text, true);
  if (msg.kind === 'unsupported') text.classList.add('placeholder');
  box.append(text);
  const meta = el(doc, 'div', 'meta');
  meta.append(el(doc, 'span', 'time', formatTime(msg.ts, now)));
  if (msg.fromMe) {
    const [cls, mark] = TICKS[msg.status] || ['tick-pending', '🕓'];
    meta.append(el(doc, 'span', 'tick ' + cls, mark));
  }
  box.append(meta);
  return box;
}
