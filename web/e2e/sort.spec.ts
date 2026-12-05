import { expect, test } from '@playwright/test';

test('sessions, workspaces and catalog items switch between recent and legacy order', async ({ page }) => {
  await page.route('**/api/groups', async route => {
    const body = await (await route.fetch()).json();
    const base = body.groups[0];
    await route.fulfill({ json: { ...body, groups: [
      { ...base, ID: 'older', Name: 'Older', Start: '2026-01-01T00:00:00Z', End: '2026-01-01T00:00:00Z', TreeTotal: 100, Children: [], ParentID: '' },
      { ...base, ID: 'newer', Name: 'Newer', Start: '2026-04-01T00:00:00Z', End: '2026-04-01T00:00:00Z', TreeTotal: 1, Children: [], ParentID: '' },
    ] } });
  });
  await page.route('**/api/workspaces', async route => {
    const rows = await (await route.fetch()).json();
    const base = rows.find((row: { Global: boolean }) => !row.Global);
    await route.fulfill({ json: [rows.find((row: { Global: boolean }) => row.Global),
      { ...base, ID: 9001, Key: 'alpha', Name: 'alpha', LastSessionAt: '2026-01-01T00:00:00Z' },
      { ...base, ID: 9002, Key: 'zulu', Name: 'zulu', LastSessionAt: '2026-04-01T00:00:00Z' }] });
  });
  await page.route('**/api/catalog/items?*', async route => {
    const rows = await (await route.fetch()).json();
    const base = rows.find((row: { Kind: string }) => row.Kind === 'skill');
    await route.fulfill({ json: [
      { ...base, ID: 9001, Key: 'skill:alpha', Name: 'alpha', LastSessionAt: '2026-01-01T00:00:00Z' },
      { ...base, ID: 9002, Key: 'skill:zulu', Name: 'zulu', LastSessionAt: '2026-04-01T00:00:00Z' },
    ] });
  });

  await page.goto('/');
  const groups = page.locator('.tree-list');
  await expect(groups.getByRole('button').first()).toContainText('Newer');
  await page.getByRole('combobox', { name: 'Sort groups' }).selectOption('tokens');
  await expect(groups.getByRole('button').first()).toContainText('Older');

  await page.goto('/#/environment');
  const workspaces = page.getByRole('navigation', { name: 'Workspaces' });
  await expect(workspaces.getByRole('button').nth(1)).toContainText('zulu');
  await workspaces.getByRole('combobox', { name: 'Sort workspaces' }).selectOption('name');
  await expect(workspaces.getByRole('button').nth(1)).toContainText('alpha');

  await page.goto('/#/catalog');
  const items = page.locator('.item-list');
  await expect(items.getByRole('button').first()).toContainText('zulu');
  await page.getByRole('combobox', { name: 'Sort items' }).selectOption('name');
  await expect(items.getByRole('button').first()).toContainText('alpha');
});
