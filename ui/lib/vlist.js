// Virtual list math for rows of varying height.

export function sumRange(heights, from, to) {
  let s = 0;
  for (let i = from; i < to; i++) s += heights[i];
  return s;
}

// visibleRange returns the rows [start, end) that intersect the viewport,
// widened by overscan rows on each side.
export function visibleRange(scrollTop, viewportH, heights, overscan) {
  const n = heights.length;
  let y = 0, i = 0;
  while (i < n && y + heights[i] <= scrollTop) y += heights[i++];
  const first = i;
  const bottom = scrollTop + viewportH;
  while (i < n && y < bottom) y += heights[i++];
  return { start: Math.max(0, first - overscan), end: Math.min(n, i + overscan) };
}
