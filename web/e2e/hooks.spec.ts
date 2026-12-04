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

test('take over a hook in place, deactivate and reactivate it', async ({ page }) => {
  await page.goto('/#/environment');
  await page.getByRole('navigation', { name: 'Workspaces' }).getByRole('button', { name: /Global/ }).click();
  await page.getByRole('button', { name: 'Take over hooks' }).click();
  await apply(page, 'Take over', 'claim hook entry');
  await expect(page.getByText(/Hooks taken over/)).toBeVisible();

  const hook = page.locator('.item-list').getByRole('button', { name: /fmt-guard\.sh/ });
  await expect(hook).toContainText('active');
  await hook.click();
  await expect(page.getByRole('textbox', { name: 'Edit location (script)' })).toHaveValue(/\/\.claude\/hooks\/fmt-guard\.sh$/);

  const placement = page.getByRole('region', { name: 'Placement in Global' });
  await placement.getByRole('button', { name: 'Deactivate' }).click();
  await apply(page, 'Deactivate', 'remove hook entry');
  await expect(hook).toContainText('inactive');

  await page.getByRole('button', { name: 'Make global' }).click();
  await apply(page, 'Make global', 'add hook entry');
  await expect(hook).toContainText('active');
});
