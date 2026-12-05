export type ActivitySort = 'recent' | 'name';

export function sortByActivity<T extends { Name: string; Key: string; LastSessionAt: string }>(rows: T[], sort: ActivitySort): T[] {
  const time = (value: string) => { const n = Date.parse(value); return Number.isNaN(n) ? 0 : n; };
  return [...rows].sort((a, b) => (sort === 'recent' ? time(b.LastSessionAt) - time(a.LastSessionAt) : 0)
    || a.Name.localeCompare(b.Name) || a.Key.localeCompare(b.Key));
}
