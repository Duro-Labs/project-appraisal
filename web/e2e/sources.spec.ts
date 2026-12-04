import { expect, test, type Page } from '@playwright/test';

async function apply(page: Page, name: string, expectChange: string) {
  const dialog = page.getByRole('dialog', { name: `Review: ${name}` });
  await expect(dialog).toHaveAttribute('aria-modal', 'true');
  await expect.poll(() => dialog.evaluate(element => element.matches(':modal'))).toBe(true);
  await expect(dialog.getByRole('list', { name: 'Changes' })).toContainText(expectChange);
  await dialog.getByRole('button', { name: 'Apply' }).click();
  await expect(dialog.getByText(/Applied · backup/)).toBeVisible();
  await dialog.getByRole('button', { name: 'Close' }).click();
}

test('an edit location shows newer in source and updates the placement', async ({ page }) => {
  const editDir = process.env.E2E_EDIT_DIR;
  if (!editDir) throw new Error('E2E_EDIT_DIR is not set');
  await page.goto('/#/catalog');
  const row = page.getByRole('button', { name: /release-notes/ });
  await row.click();
  await page.getByRole('textbox', { name: 'Edit location' }).fill(editDir);
  await page.getByRole('button', { name: 'Set edit location' }).click();
  await apply(page, 'Set edit location', 'release-notes');
  await expect(page.getByText('Edit location: newer than the catalog')).toBeVisible();
  await expect(row).toContainText('newer in source');

  await page.getByRole('button', { name: 'Make global' }).click();
  await apply(page, 'Make global', 'release-notes');
  const placement = page.getByRole('region', { name: /Placement in/ }).first();
  await placement.getByRole('button', { name: 'Update from source' }).click();
  await apply(page, 'Update from source', 'release-notes');
  await expect(row).not.toContainText('newer in source');
  await expect(page.getByText('Edit location: matches the catalog')).toBeVisible();
});
