import { expect, test, type Page } from '@playwright/test';

async function apply(page: Page, name: string, expectChange: string) {
  const dialog = page.getByRole('dialog', { name: `Review: ${name}` });
  await expect(dialog.getByRole('list', { name: 'Changes' })).toContainText(expectChange);
  await dialog.getByRole('button', { name: 'Apply' }).click();
  await expect(dialog.getByText(/Applied · backup/)).toBeVisible();
  await dialog.getByRole('button', { name: 'Close' }).click();
}

test('take over a Global plugin, exclude it from a project and undo', async ({ page }) => {
  await page.goto('/#/environment');
  const workspaces = page.getByRole('navigation', { name: 'Workspaces' });
  await workspaces.getByRole('button', { name: /Global/ }).click();
  await page.getByRole('button', { name: 'Take over plugins' }).click();
  await apply(page, 'Take over', 'claim setting');
  await expect(page.getByText(/Plugins taken over/)).toBeVisible();

  const plugin = page.locator('.item-list').getByRole('button', { name: /fixture-plugin@fixture-market/ });
  await expect(plugin).toContainText('active');
  await plugin.click();
  const exclude = page.locator('section.exclude');
  await expect(exclude.getByRole('checkbox', { name: 'Codex' })).toBeDisabled();
  await expect(exclude).toContainText('Codex (plugins for Codex and Cursor are not managed)');
  await exclude.getByRole('combobox', { name: 'Exclude from' }).selectOption({ label: 'example-app' });
  await exclude.getByRole('button', { name: 'Exclude from project' }).click();
  await apply(page, 'Exclude from project', 'add setting');

  const excluded = page.getByRole('region', { name: 'Exclusion in example-app' });
  await expect(excluded).toContainText('example-app · excluded');
  await expect(excluded).toContainText('.claude/settings.local.json');
  await workspaces.getByRole('button', { name: /example-app/ }).click();
  await expect(page.locator('.item-list').getByRole('button', { name: /fixture-plugin@fixture-market/ })).toContainText('excluded here');

  await page.locator('.item-list').getByRole('button', { name: /fixture-plugin@fixture-market/ }).click();
  await page.getByRole('region', { name: 'Exclusion in example-app' }).getByRole('button', { name: 'Undo exclusion' }).click();
  await apply(page, 'Undo exclusion', 'remove setting');
  await expect(page.getByRole('region', { name: 'Exclusion in example-app' })).toContainText('example-app · inactive');
});
