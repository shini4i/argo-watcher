import { expect, test } from '@playwright/test';
import { seedTask, waitForDeployed } from '../helpers';

// Real localStorage and a real history stack: jsdom models neither, so a filter
// coming back from either one on Back is only caught here.
test.describe('task list Back navigation', () => {
  test('a stale app in the saved list state does not return on Back', async ({ page, request }) => {
    const id = await seedTask(request, 'list-back');
    await waitForDeployed(request, id);

    // The shape an earlier build left behind: a top-level `app` beside the list params.
    await page.goto('/');
    await page.evaluate(() => {
      localStorage.setItem(
        'RaStore.recentTasks',
        JSON.stringify({ app: 'abc', filter: {}, sort: 'created', order: 'DESC', page: 1, perPage: 25 }),
      );
    });
    await page.reload();

    await page.getByRole('link', { name: 'View', exact: true }).first().click();
    await expect(page.getByRole('button', { name: /copy task id/i })).toBeVisible();
    await page.getByRole('button', { name: 'Back', exact: true }).click();

    await expect(page.getByRole('columnheader', { name: 'Application' })).toBeVisible();
    await expect(page.getByRole('button', { name: /Remove filter app/i })).toHaveCount(0);
    expect(new URL(page.url()).searchParams.has('app')).toBe(false);
  });

  test('a search set before VIEW is still set after Back', async ({ page, request }) => {
    const author = 'list-back-search';
    const id = await seedTask(request, author);
    await waitForDeployed(request, id);

    await page.goto('/');
    await page.getByPlaceholder('Search app, author, image…').fill(author);
    const chip = page.getByRole('button', { name: `Remove filter search ${author}` });
    await expect(chip).toBeVisible();

    await page.getByRole('link', { name: 'View', exact: true }).first().click();
    await expect(page.getByRole('button', { name: /copy task id/i })).toHaveText(id);
    await page.getByRole('button', { name: 'Back', exact: true }).click();

    await expect(chip).toBeVisible();
  });
});
