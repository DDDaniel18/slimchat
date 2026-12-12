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
