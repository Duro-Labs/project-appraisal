import { expect, test } from '@playwright/test';

test('Environment shows workspaces, source states and a version diff', async ({ page }) => {
  await page.goto('/#/environment');
  const workspaces = page.getByRole('navigation', { name: 'Workspaces' });
  await expect(workspaces.getByRole('button').nth(1)).toContainText('Global');
  await workspaces.getByRole('button', { name: /Global/ }).click();
  const releaseNotes = page.getByRole('button', { name: /release-notes/ });
  await expect(releaseNotes).toContainText('on disk · in catalog');
  await expect(page.getByRole('button', { name: /skill-installer/ })).toContainText('built into Codex');
  await expect(page.getByRole('button', { name: /branch-only/ })).toContainText('found here');
  await expect(page.getByRole('button', { name: /settings\.json/ })).toContainText('not ingested');
  await releaseNotes.click();
  await expect(page.getByRole('heading', { name: 'release-notes', level: 2 })).toBeVisible();
  await expect(page.getByText(/teammate@teammate-laptop/)).toBeVisible();
  await page.getByRole('button', { name: 'Compare' }).click();
  await expect(page.getByRole('table', { name: 'diff SKILL.md' }).locator('tr.op-replace')).toContainText('Teammate version.');
  await workspaces.getByRole('button', { name: /example-app/ }).click();
  await expect(page.getByRole('button', { name: /scratch/ })).toContainText('not ingested');
  await expect(page.getByRole('button', { name: /AGENTS\.md/ })).toContainText('on disk · in catalog');
  await workspaces.getByRole('button', { name: 'Catalog' }).click();
  await page.getByRole('combobox', { name: 'Tool' }).selectOption('Cursor');
  await expect(page.getByRole('button', { name: /typescript\.mdc/ })).toBeVisible();
  await expect(page.getByRole('button', { name: /CLAUDE\.md/ })).toHaveCount(0);
  await page.getByRole('combobox', { name: 'Tool' }).selectOption('');
  await page.getByRole('combobox', { name: 'Origin' }).selectOption('teammate@teammate-laptop');
  await expect(page.getByRole('button', { name: /pr-review/ })).toBeVisible();
  await expect(page.getByRole('button', { name: /typescript\.mdc/ })).toHaveCount(0);
});
