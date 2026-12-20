import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fakeDoc } from './fakedom.mjs';
import { renderMessage, renderChatRow, formatTime } from '../lib/render.js';

const base = { id: 'M1', chat: 'c', sender: 's', senderName: 'Dana', fromMe: false, ts: 1700000000, kind: 'text', text: 'hi', status: 0 };

test('renderMessage escapes', () => {
  const evil = '<img src=x onerror=alert(1)>';
  const el = renderMessage(fakeDoc, { ...base, text: evil }, { isGroup: true });
  assert.equal(el.find('text').textContent, evil);
  assert.ok(el.all().every(e => !e.innerHTMLUsed), 'innerHTML must never be used');
});

test('renderMessage dir auto', () => {
  const el = renderMessage(fakeDoc, { ...base, text: 'שלום world' }, { isGroup: true });
  assert.equal(el.find('text').dir, 'auto');
  assert.equal(el.find('sender').dir, 'auto');
  const row = renderChatRow(fakeDoc, { jid: 'c', name: 'משפחה', lastPreview: 'מה נשמע', lastTS: 0, unread: 0 }, Date.now());
  assert.equal(row.find('name').dir, 'auto');
  assert.equal(row.find('preview').dir, 'auto');
});

test('renderMessage group sender', () => {
  assert.equal(renderMessage(fakeDoc, base, { isGroup: true }).find('sender').textContent, 'Dana');
  assert.equal(renderMessage(fakeDoc, base, { isGroup: false }).find('sender'), undefined);
  assert.equal(renderMessage(fakeDoc, { ...base, fromMe: true }, { isGroup: true }).find('sender'), undefined);
});

test('renderMessage ticks', () => {
  const tick = s => renderMessage(fakeDoc, { ...base, fromMe: true, status: s }, {}).find('tick');
  assert.ok(tick(1).classList.contains('tick-sent'));
  assert.ok(tick(2).classList.contains('tick-delivered'));
  assert.ok(tick(3).classList.contains('tick-read'));
  assert.equal(renderMessage(fakeDoc, { ...base, status: 3 }, {}).find('tick'), undefined);
});

test('renderMessage direction classes and id', () => {
  const out = renderMessage(fakeDoc, { ...base, fromMe: true }, {});
  assert.ok(out.classList.contains('out'));
  assert.equal(out.dataset.id, 'M1');
  assert.ok(renderMessage(fakeDoc, base, {}).classList.contains('in'));
});

test('renderMessage unsupported', () => {
  const el = renderMessage(fakeDoc, { ...base, kind: 'unsupported', text: '[sticker]' }, {});
  assert.ok(el.find('text').classList.contains('placeholder'));
  assert.equal(el.find('text').textContent, '[sticker]');
});

test('renderChatRow unread badge and fallback name', () => {
  const row = renderChatRow(fakeDoc, { jid: '972500000001@s.whatsapp.net', name: '', lastPreview: '', lastTS: 0, unread: 4 }, Date.now());
  assert.equal(row.find('badge').textContent, '4');
  assert.equal(row.find('name').textContent, '+972500000001');
  const read = renderChatRow(fakeDoc, { jid: 'x', name: 'X', lastPreview: '', lastTS: 0, unread: 0 }, Date.now());
  assert.equal(read.find('badge'), undefined);
});

test('formatTime', () => {
  const now = new Date(2026, 11, 12, 18, 0).getTime();
  const sec = d => Math.floor(d.getTime() / 1000);
  assert.equal(formatTime(sec(new Date(2026, 11, 12, 14, 5)), now), '14:05');
  assert.equal(formatTime(sec(new Date(2026, 11, 3, 9, 0)), now), '03/12');
});

test('renderMessage failed send', () => {
  const t = renderMessage(fakeDoc, { ...base, fromMe: true, status: -1 }, {}).find('tick');
  assert.ok(t.classList.contains('tick-failed'));
  assert.equal(t.textContent, '⚠ not sent');
});

const murl = m => `media?chat=${m.chat}&id=${m.id}`;

test('image: sized box from w/h, thumbnail first, full file lazily', () => {
  const m = { ...base, kind: 'image', text: 'כיתוב', extra: '{"w":1200,"h":800,"thumb":"data:image/jpeg;base64,AA=="}' };
  const el = renderMessage(fakeDoc, m, { mediaURL: murl });
  const box = el.find('media-image');
  assert.equal(box.style.width, '300px');
  assert.equal(box.style.height, '200px');
  assert.equal(box.style.backgroundImage, 'url("data:image/jpeg;base64,AA==")');
  const img = box.children[0];
  assert.equal(img.src, 'media?chat=c&id=M1');
  assert.equal(img.loading, 'lazy');
  assert.equal(box.dataset.action, 'view');
  assert.equal(el.find('text').textContent, 'כיתוב');
});

test('tall image is capped', () => {
  const el = renderMessage(fakeDoc, { ...base, kind: 'image', text: '', extra: '{"w":600,"h":1800}' }, { mediaURL: murl });
  const box = el.find('media-image');
  assert.equal(box.style.height, '360px');
  assert.equal(box.style.width, '120px');
  assert.equal(el.find('text'), undefined, 'no empty caption row');
});

test('sticker has no bubble', () => {
  const el = renderMessage(fakeDoc, { ...base, kind: 'sticker', text: '', extra: '{"w":512,"h":512}' }, { mediaURL: murl });
  assert.ok(el.classList.contains('bare'));
  assert.equal(el.find('media-sticker').src, 'media?chat=c&id=M1');
});

test('voice note: audio element that does not preload', () => {
  const el = renderMessage(fakeDoc, { ...base, kind: 'ptt', text: '', extra: '{"secs":7}' }, { mediaURL: murl });
  const a = el.find('media-audio');
  assert.equal(a.tagName, 'AUDIO');
  assert.equal(a.preload, 'none');
  assert.equal(a.controls, true);
  assert.equal(a.src, 'media?chat=c&id=M1');
});

test('video: poster with play button and duration, video only on click', () => {
  const el = renderMessage(fakeDoc, { ...base, kind: 'video', text: '', extra: '{"w":640,"h":360,"secs":75}' }, { mediaURL: murl });
  const box = el.find('media-video');
  assert.equal(box.dataset.action, 'play');
  assert.equal(el.find('duration').textContent, '1:15');
  assert.ok(!el.all().some(e => e.tagName === 'VIDEO'));
});

test('document: name and size, opens on click', () => {
  const el = renderMessage(fakeDoc, { ...base, kind: 'document', text: '', extra: '{"name":"חשבונית.pdf","size":48213}' }, { mediaURL: murl });
  const doc = el.find('media-doc');
  assert.equal(doc.dataset.action, 'open');
  assert.equal(el.find('doc-name').textContent, 'חשבונית.pdf');
  assert.equal(el.find('doc-name').dir, 'auto');
  assert.equal(el.find('doc-size').textContent, '47 KB');
});

test('quoted reply shows who and what', () => {
  const el = renderMessage(fakeDoc, { ...base, quotedId: 'Q1', quotedSender: 'x@s.whatsapp.net', quotedText: '📷 נוף' },
    { names: j => j === 'x@s.whatsapp.net' ? 'Dana' : '' });
  const q = el.find('quote');
  assert.equal(q.dataset.action, 'jump');
  assert.equal(q.dataset.target, 'Q1');
  assert.equal(el.find('quote-name').textContent, 'Dana');
  assert.equal(el.find('quote-text').textContent, '📷 נוף');
  assert.equal(el.find('quote-text').dir, 'auto');
});

test('reactions are grouped with counts, mine highlighted', () => {
  const el = renderMessage(fakeDoc, { ...base, reactions: [
    { sender: 'a', emoji: '👍' }, { sender: 'b', emoji: '👍' }, { sender: 'me', emoji: '❤️', fromMe: true }] }, {});
  const chips = el.find('reactions').children;
  assert.equal(chips.length, 2);
  assert.equal(chips[0].textContent, '👍 2');
  assert.equal(chips[1].textContent, '❤️');
  assert.ok(chips[1].classList.contains('mine'));
});

test('deleted and edited messages', () => {
  const del = renderMessage(fakeDoc, { ...base, revoked: true, text: '', kind: 'image' }, {});
  assert.equal(del.find('text').textContent, '🚫 This message was deleted');
  assert.equal(del.find('media-image'), undefined);
  const ed = renderMessage(fakeDoc, { ...base, edited: true }, {});
  assert.equal(ed.find('edited').textContent, 'edited');
});

test('poll shows options with counts and my choice', () => {
  const m = { ...base, kind: 'poll', text: 'מתי?', extra: '{"options":["שישי","שבת"],"max":1}',
    votes: [{ voter: 'a', options: ['שישי'] }, { voter: 'b', options: ['שישי'] }, { voter: 'me', options: ['שבת'], fromMe: true }] };
  const el = renderMessage(fakeDoc, m, {});
  assert.equal(el.find('poll-title').textContent, 'מתי?');
  const opts = el.all().filter(e => e.classList.contains('poll-option'));
  assert.equal(opts.length, 2);
  assert.equal(opts[0].dataset.action, 'vote');
  assert.equal(opts[0].dataset.option, 'שישי');
  assert.equal(opts[0].find('poll-count').textContent, '2');
  assert.ok(opts[1].classList.contains('chosen'));
  assert.equal(opts[0].find('poll-bar').style.width, '67%');
  assert.equal(el.find('poll-hint').textContent, 'Select one');
});

test('location and contact', () => {
  const loc = renderMessage(fakeDoc, { ...base, kind: 'location', text: '', extra: '{"lat":1,"lng":2,"name":"Dizengoff","address":"Tel Aviv"}' }, {});
  assert.equal(loc.find('media-location').dataset.action, 'map');
  assert.equal(loc.find('loc-name').textContent, 'Dizengoff');
  const ct = renderMessage(fakeDoc, { ...base, kind: 'contact', text: '', extra: '{"name":"Yossi","phones":["+972 50"]}' }, {});
  assert.equal(ct.find('contact-name').textContent, 'Yossi');
  assert.equal(ct.find('contact-phone').textContent, '+972 50');
});

test('chat row: pinned and muted marks, grey badge when muted', () => {
  const row = renderChatRow(fakeDoc, { jid: 'c', name: 'x', lastTS: 0, unread: 3, pinned: true, muted: true }, Date.now());
  assert.ok(row.find('icon-pinned'));
  assert.ok(row.find('icon-muted'));
  assert.ok(row.find('badge').classList.contains('quiet'));
});

test('typing replaces the preview; last seen text', async () => {
  const { lastSeenText } = await import('../lib/render.js');
  const row = renderChatRow(fakeDoc, { jid: 'c', name: 'x', lastPreview: 'hi', lastTS: 0, unread: 0 }, Date.now(), 'typing…');
  assert.equal(row.find('preview').textContent, 'typing…');
  assert.ok(row.find('preview').classList.contains('typing'));
  const now = new Date(2026, 11, 20, 18, 0).getTime();
  assert.equal(lastSeenText(new Date(2026, 11, 20, 14, 2).getTime() / 1000, now), 'last seen today at 14:02');
  assert.equal(lastSeenText(new Date(2026, 11, 3, 9, 15).getTime() / 1000, now), 'last seen 03/12 at 09:15');
});

test('mentions become names, links become clickable, never via innerHTML', () => {
  const m = { ...base, text: '@972500000002 תראה https://example.com/a?b=1 וגם @123', extra: '{"mentions":{"972500000002":"Bob"}}' };
  const el = renderMessage(fakeDoc, m, {});
  const t = el.find('text');
  assert.equal(t.textContent, '@Bob תראה https://example.com/a?b=1 וגם @123');
  assert.equal(el.find('mention').textContent, '@Bob');
  const a = el.find('link');
  assert.equal(a.dataset.action, 'url');
  assert.equal(a.dataset.url, 'https://example.com/a?b=1');
  assert.ok(el.all().every(e => !e.innerHTMLUsed));
});

test('avatar: initials under a lazy picture, clickable to the profile', async () => {
  const { renderAvatar } = await import('../lib/render.js');
  const a = renderAvatar(fakeDoc, 'x@s.whatsapp.net', 'דנה כהן', 'avatar?jid=x', 40);
  assert.equal(a.find('avatar-initial').textContent, 'ד');
  assert.equal(a.dataset.action, 'profile');
  assert.equal(a.dataset.jid, 'x@s.whatsapp.net');
  const img = a.children.find(c => c.tagName === 'IMG');
  assert.equal(img.loading, 'lazy');
  assert.equal(img.src, 'avatar?jid=x');
  assert.equal(a.style.width, '40px');
});

test('group message shows the sender avatar only when asked (first of a run)', () => {
  const opts = { isGroup: true, avatarURL: j => 'avatar?jid=' + j };
  const first = renderMessage(fakeDoc, { ...base, sender: 'dana@s.whatsapp.net' }, { ...opts, showAvatar: true });
  assert.ok(first.find('avatar'));
  assert.ok(first.classList.contains('grouped'));
  const next = renderMessage(fakeDoc, { ...base, sender: 'dana@s.whatsapp.net' }, { ...opts, showAvatar: false });
  assert.equal(next.find('avatar'), undefined);
  assert.ok(next.classList.contains('grouped'));
});

test('day labels: today, yesterday, weekday, full date', async () => {
  const { dayLabel } = await import('../lib/render.js');
  const now = new Date(2026, 11, 20, 18, 0).getTime();
  const at = (d, h = 10) => new Date(2026, 11, d, h).getTime() / 1000;
  assert.equal(dayLabel(at(20), now), 'Today');
  assert.equal(dayLabel(at(19, 23), now), 'Yesterday');
  assert.equal(dayLabel(at(16), now), 'Wednesday');
  assert.equal(dayLabel(new Date(2025, 0, 5).getTime() / 1000, now), '05/01/2025');
});

test('a message that starts a day carries the date chip', () => {
  const el = renderMessage(fakeDoc, base, { day: 'Today' });
  assert.equal(el.find('day-chip').textContent, 'Today');
  assert.equal(renderMessage(fakeDoc, base, {}).find('day-chip'), undefined);
});
