import { expect, test, type Page } from '@playwright/test';

async function apply(page: Page, name: string, expectChange: string) {
  const dialog = page.getByRole('dialog', { name: `Review: ${name}` });
  await expect(dialog.getByRole('list', { name: 'Changes' })).toContainText(expectChange);
  await dialog.getByRole('button', { name: 'Apply' }).click();
  await expect(dialog.getByText(/Applied · backup/)).toBeVisible();
  await dialog.getByRole('button', { name: 'Close' }).click();
}

test('make a rule section global as a Claude rule file and a Codex block, then deactivate it', async ({ page }) => {
  await page.goto('/#/environment');
  await page.getByRole('navigation', { name: 'Workspaces' }).getByRole('button', { name: /Global/ }).click();
  const rule = page.locator('.item-list').getByRole('button', { name: /RULES\.md#testing/ });
  await rule.click();
  await page.getByRole('button', { name: 'Make global' }).click();
  await apply(page, 'Make global', 'rules/rules-testing.md');
  const placement = page.getByRole('region', { name: 'Placement in Global' });
  await expect(placement).toContainText('active');
  await expect(placement).toContainText('.claude/rules/rules-testing.md');
  await expect(placement).toContainText('.codex/AGENTS.md');
  await placement.getByRole('button', { name: 'Deactivate' }).click();
  await apply(page, 'Deactivate', 'rules/rules-testing.md');
  await expect(placement).toContainText('inactive');
});
