import { expect, test } from '@playwright/test';
import { buildTasks, stubTasksApi, viewLinks } from '../tasksApi';

// With site data blocked, reading the storage property itself throws. Code that reads it
// while a module evaluates kills the app before anything renders.
test('the app works with site data blocked', async ({ page }) => {
  await page.addInitScript(() => {
    for (const name of ['localStorage', 'sessionStorage']) {
      Object.defineProperty(window, name, {
        configurable: true,
        get() {
          throw new DOMException('Access is denied for this document.', 'SecurityError');
        },
      });
    }
  });
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(error.message));
  await stubTasksApi(page, buildTasks(30, index => (index <= 2 ? { status: 'failed' } : {})));

  await page.goto('/');
  await expect(viewLinks(page)).toHaveCount(25);
  await page.getByRole('tab', { name: /^Failed/ }).click();
  await expect(viewLinks(page)).toHaveCount(2);

  await page.getByRole('link', { name: 'History', exact: true }).click();
  await expect(page).toHaveURL(/\/history$/);
  await expect(viewLinks(page)).toHaveCount(25);

  await page.getByRole('link', { name: 'Overview', exact: true }).click();
  await expect(page.getByText('Needs attention')).toBeVisible();
  expect(errors).toEqual([]);
});
