import { expect, test } from '@playwright/test';

test('suggest adds a tagged skill to a project', async ({ page }) => {
  await page.goto('/#/environment');
  await page.getByRole('navigation', { name: 'Workspaces' }).getByRole('button', { name: /example-app/ }).click();
  await page.getByRole('button', { name: 'Suggest' }).click();
  const dialog = page.getByRole('dialog', { name: 'Suggestions' });
  await expect(dialog.getByRole('group', { name: 'Core (any project)' })).toContainText('pr-review');
  await dialog.getByRole('button', { name: 'Add 1 to project' }).click();
  await expect(dialog.getByRole('list', { name: 'Results' })).toContainText('Added pr-review');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(page.locator('.item-list').getByRole('button', { name: /pr-review/ })).toContainText('active');
  await page.getByRole('button', { name: 'Suggest' }).click();
  await expect(dialog.getByRole('checkbox', { name: /pr-review/ })).toBeDisabled();
});
