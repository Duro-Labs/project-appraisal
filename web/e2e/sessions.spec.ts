import { expect, test } from '@playwright/test';

test('Sessions filters a seeded group and keeps a rename', async ({ page }) => {
  await page.goto('/');
  const row = page.getByRole('button', { name: /Release notes for example-app/ });
  await expect(row).toBeVisible();
  await expect(page.getByText(/1 groups · 1\.5k tokens/)).toBeVisible();
  await page.getByPlaceholder('Filter by name, path, title or content').fill('no-such-thing');
  await expect(row).toHaveCount(0);
  await page.getByPlaceholder('Filter by name, path, title or content').fill('example-app');
  await row.click();
  await page.getByRole('textbox', { name: 'Group name' }).fill('E2E rename');
  await page.getByRole('button', { name: 'Rename' }).click();
  await page.reload();
  await expect(page.getByRole('button', { name: /E2E rename/ })).toBeVisible();
});
