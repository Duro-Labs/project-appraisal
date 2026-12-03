import { groupByKind, stateLabel } from './state';

test('workspace states explain whether an item is usable from this location', () => {
  const row = { ItemID: 0, Kind: 'skill', Name: 'x', Description: '', Tools: [], State: 'builtin', Reason: '', Builtin: 'Codex', Paths: [], PlacementID: 0, VersionID: 0 };
  expect(stateLabel(row)).toBe('built into Codex');
  expect(stateLabel({ ...row, State: 'unmanaged' })).toBe('on disk · in catalog');
  expect(stateLabel({ ...row, State: 'found_here' })).toBe('found here');
  expect(stateLabel({ ...row, State: 'not_ingested' })).toBe('not ingested');
});

test('known kinds lead in stable order', () => {
  expect(groupByKind([{ Kind: 'hook' }, { Kind: 'zz' }, { Kind: 'skill' }, { Kind: 'skill' }]).map(g => `${g.kind}:${g.rows.length}`)).toEqual(['skill:2', 'hook:1', 'zz:1']);
});
