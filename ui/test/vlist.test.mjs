import { test } from 'node:test';
import assert from 'node:assert/strict';
import { visibleRange, sumRange } from '../lib/vlist.js';

test('visibleRange fixed heights', () => {
  const h = new Array(1000).fill(40);
  assert.deepEqual(visibleRange(4000, 800, h, 5), { start: 95, end: 125 });
});

test('visibleRange clamps at the ends', () => {
  const h = new Array(10).fill(40);
  assert.deepEqual(visibleRange(0, 800, h, 5), { start: 0, end: 10 });
  assert.deepEqual(visibleRange(0, 800, [], 5), { start: 0, end: 0 });
});

test('visibleRange variable heights', () => {
  const h = [100, 10, 10, 10, 100, 100];
  // viewport 105..135 covers rows 1..3 (100-130) and row 4 (130-230)
  assert.deepEqual(visibleRange(105, 30, h, 0), { start: 1, end: 5 });
});

test('sumRange', () => {
  assert.equal(sumRange([1, 2, 3, 4], 1, 3), 5);
  assert.equal(sumRange([1, 2], 0, 0), 0);
});
