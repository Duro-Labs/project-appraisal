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

test('add to a project, deactivate, take over and restore', async ({ page }) => {
  await page.goto('/#/environment');
  const workspaces = page.getByRole('navigation', { name: 'Workspaces' });

  const main = page.getByRole('navigation', { name: 'Main' });
  await main.getByRole('button', { name: 'Catalog' }).click();
  await page.getByRole('button', { name: /release-notes/ }).click();
  await page.getByRole('combobox', { name: 'Project' }).selectOption({ label: 'example-app' });
  await page.getByRole('button', { name: 'Add to project' }).click();
  await apply(page, 'Add to project', '.claude/skills/release-notes/SKILL.md');

  await main.getByRole('button', { name: 'Environment' }).click();
  await workspaces.getByRole('button', { name: /example-app/ }).click();
  const releaseNotes = page.getByRole('button', { name: /release-notes/ });
  await expect(releaseNotes).toContainText(/(?<!in)active/);
  await releaseNotes.click();
  await page.getByRole('region', { name: 'Placement in example-app' }).getByRole('button', { name: 'Deactivate' }).click();
  await apply(page, 'Deactivate', '.claude/skills/release-notes/SKILL.md');
  await expect(releaseNotes).toContainText('inactive');

  await expect(page.getByRole('button', { name: /lint-rules/ })).toContainText('on disk · in catalog');
  await page.getByRole('button', { name: 'Take over skills' }).click();
  await apply(page, 'Take over skills', '.claude/skills/lint-rules');
  await expect(page.getByRole('button', { name: /lint-rules/ })).toHaveCount(0);
  await expect(page.getByText(/Skills taken over/)).toBeVisible();

  await workspaces.getByRole('button', { name: 'Backups' }).click();
  const backups = page.getByRole('table', { name: 'Backups' });
  await expect(backups.getByRole('row')).toHaveCount(4);
  await backups.getByRole('row', { name: /Take over skills/ }).getByRole('button', { name: 'Restore' }).click();
  await apply(page, 'Restore backup', 'lint-rules');

  await workspaces.getByRole('button', { name: /example-app/ }).click();
  await expect(page.getByRole('button', { name: /lint-rules/ })).toContainText('on disk · in catalog');
});
