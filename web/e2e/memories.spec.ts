import { expect, test, type Page } from '@playwright/test';

async function apply(page: Page, name: string, expectChange: string) {
  const dialog = page.getByRole('dialog', { name: `Review: ${name}` });
  await expect(dialog.getByRole('list', { name: 'Changes' })).toContainText(expectChange);
  await dialog.getByRole('button', { name: 'Apply' }).click();
  await expect(dialog.getByText(/Applied · backup/)).toBeVisible();
  await dialog.getByRole('button', { name: 'Close' }).click();
}

test('take over project memories in place, deactivate and re-add one', async ({ page }) => {
  await page.goto('/#/environment');
  await page.getByRole('navigation', { name: 'Workspaces' }).getByRole('button', { name: /example-app/ }).click();
  await page.getByRole('button', { name: 'Take over memories' }).click();
  await apply(page, 'Take over', 'claim index line');
  await expect(page.getByText(/Memories taken over/)).toBeVisible();

  const memory = page.locator('.item-list').getByRole('button', { name: /testing-style\.md/ });
  await expect(memory).toContainText('active');
  await memory.click();
  await expect(page.getByRole('button', { name: 'Make global' })).toHaveCount(0);

  const placement = page.getByRole('region', { name: /^Placement in / });
  await expect(placement).toContainText(/memory\/testing-style\.md/);
  await placement.getByRole('button', { name: 'Deactivate' }).click();
  await apply(page, 'Deactivate', 'edit memory index');
  await expect(memory).toContainText('inactive');

  await page.getByRole('button', { name: 'Add to project' }).click();
  await apply(page, 'Add to project', 'write memory file');
  await expect(memory).toContainText('active');
});
