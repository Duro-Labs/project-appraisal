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

test('summary counts roots without double counting nested groups', () => {
  expect(summary([g('a'), g('b')], '', 2)).toBe('2 groups · 2 tokens · 2 stale decisions');
  expect(summary([g('a'), g('b')], '/work/a', 0)).toBe('1 of 2 groups match · 1 tokens');
});
