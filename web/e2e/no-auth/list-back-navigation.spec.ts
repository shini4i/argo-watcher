import { expect, test } from '@playwright/test';
import { seedTask, waitForDeployed } from '../helpers';
import { buildTasks, stubTasksApi, viewLinks } from '../tasksApi';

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

  test('Back returns to the scroll position, and a filter change keeps it', async ({ page }) => {
    await stubTasksApi(page, buildTasks(50));
    await page.goto('/tasks');
    await expect(viewLinks(page)).toHaveCount(25);
    const scrollY = () => page.evaluate(() => Math.round(window.scrollY));

    const link = viewLinks(page).nth(15);
    await link.scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollTo(0, 400));
    await expect.poll(scrollY).toBe(400);

    // Clicked from script: Playwright's own click may scroll the page first.
    await link.evaluate((element: HTMLElement) => element.click());
    await expect(page).toHaveURL(/\/task\//);
    await expect.poll(scrollY).toBe(0);
    await page.goBack();
    await expect(viewLinks(page)).toHaveCount(25);
    await expect.poll(scrollY).toBe(400);

    await page.keyboard.press('a');
    await page.keyboard.press('/');
    // Focusing the box scrolls it into view, which would undo a scroll made before it.
    await expect(page.getByPlaceholder('Search app, author, image…')).toBeFocused();
    await page.evaluate(() => window.scrollTo(0, 400));
    await page.keyboard.type('service');
    await expect(page).toHaveURL(/search=service/);
    await expect(viewLinks(page)).toHaveCount(25);
    expect(await scrollY()).toBeGreaterThan(0);
  });
});
