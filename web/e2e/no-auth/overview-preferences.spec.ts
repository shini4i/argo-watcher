import { expect, test, type Page } from '@playwright/test';

const unpin = (page: Page, app: string) => page.getByRole('button', { name: `Unpin ${app}` });

test('a shared pin link is adopted, leaves the URL, and survives a later visit', async ({ page }) => {
  await page.goto('/overview?pinned=checkout,billing');

  await expect(unpin(page, 'checkout')).toBeVisible();
  await expect(unpin(page, 'billing')).toBeVisible();
  await expect(page).toHaveURL(/\/overview$/);

  await page.goto('/overview');
  await unpin(page, 'checkout').click();
  await expect(unpin(page, 'checkout')).toHaveCount(0);
  await page.goto('/overview');

  await expect(unpin(page, 'billing')).toBeVisible();
  await expect(unpin(page, 'checkout')).toHaveCount(0);
});

test('the chosen time window is remembered', async ({ page }) => {
  await page.goto('/overview');
  await page.getByRole('tab', { name: '7 d' }).click();

  await page.goto('/overview');

  await expect(page.getByRole('tab', { name: '7 d' })).toHaveAttribute('aria-selected', 'true');
});

// The exact keys released versions wrote: an upgrade must keep reading them.
test('preferences saved by an earlier release still apply', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('RaStore.argo-watcher.pinnedApps', JSON.stringify(['checkout']));
    localStorage.setItem('RaStore.overview.window', JSON.stringify('30d'));
  });

  await page.goto('/overview');

  await expect(unpin(page, 'checkout')).toBeVisible();
  await expect(page.getByRole('tab', { name: '30 d' })).toHaveAttribute('aria-selected', 'true');
});
