import type { Group, Session } from '../api/types';

export const s = (ID: string, Child = false): Session => ({ ID, Provider: 'claude', Title: ID, Scope: '', Cwd: '/work/' + ID, Start: '', Tokens: 1, Child });
export const g = (ID: string, over: Partial<Group> = {}): Group => ({
  ID, Name: '', Suggested: ID, ParentID: '', Scope: '', Roots: [ID], Children: [],
  Totals: { Input: 0, Output: 0, CacheRead: 0, CacheWrite: 0, Reasoning: 0, Calls: 0, Total: 1, ByModel: {}, ByProvider: {} },
  TreeTotal: 1, Start: '', End: '', Sessions: [s(ID)], ...over,
});
