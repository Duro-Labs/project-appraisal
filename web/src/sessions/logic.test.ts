import { g, s } from './fixtures';
import { splitDecisions, summary, visibleTree } from './logic';

test('split preserves the remainder and selected grouping', () => {
  const group = g('claude:c', { Sessions: [s('claude:c'), s('claude:x'), s('claude:y'), s('claude:d'), s('claude:sub', true)] });
  expect(splitDecisions(group, ['claude:x', 'claude:y'], true)).toEqual([
    { Kind: 'merge', A: 'claude:c', B: 'claude:d', Name: '' },
    { Kind: 'detach', A: 'claude:x', B: '', Name: '' },
    { Kind: 'detach', A: 'claude:y', B: '', Name: '' },
    { Kind: 'merge', A: 'claude:x', B: 'claude:y', Name: '' },
  ]);
});

test('tree keeps matching descendants and orders children by tokens', () => {
  const parent = g('p', { Children: ['a', 'b'] });
  const a = g('a', { ParentID: 'p', TreeTotal: 1 });
  const b = g('b', { ParentID: 'p', TreeTotal: 5, Sessions: [{ ...s('b'), Cwd: '/work/example-app' }] });
  expect(visibleTree([parent, a, b], '').map(r => `${r.group.ID}:${r.depth}`)).toEqual(['p:0', 'b:1', 'a:1']);
  expect(visibleTree([parent, a, b], 'example-app').map(r => r.group.ID)).toEqual(['p', 'b']);
});

test('recent order uses the latest nested session for roots and children', () => {
  const parent = g('parent', { End: '2026-01-01T00:00:00Z', Children: ['older', 'newer'] });
  const older = g('older', { ParentID: 'parent', End: '2026-02-01T00:00:00Z', TreeTotal: 20 });
  const newer = g('newer', { ParentID: 'parent', End: '2026-04-01T00:00:00Z', TreeTotal: 1 });
  const middle = g('middle', { End: '2026-03-01T00:00:00Z', TreeTotal: 100 });
  expect(visibleTree([middle, parent, older, newer], '', 'recent').map(row => row.group.ID)).toEqual(['parent', 'newer', 'older', 'middle']);
  expect(visibleTree([middle, parent, older, newer], '', 'tokens').map(row => row.group.ID)).toEqual(['middle', 'parent', 'older', 'newer']);
});

test('summary counts roots without double counting nested groups', () => {
  expect(summary([g('a'), g('b')], '', 2)).toBe('2 groups · 2 tokens · 2 stale decisions');
  expect(summary([g('a'), g('b')], '/work/a', 0)).toBe('1 of 2 groups match · 1 tokens');
});
