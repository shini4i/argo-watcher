import { expect, test, type Page } from '@playwright/test';
import { appCell, appName, buildTasks, requestedFilters, stubTasksApi, viewLinks } from '../tasksApi';

const searchParams = (page: Page): Record<string, string> =>
  Object.fromEntries(new URL(page.url()).searchParams);

const searchBox = (page: Page) => page.getByRole('textbox', { name: 'Search tasks' });

const statusTab = (page: Page, name: string) =>
  page.getByRole('tablist', { name: 'Status filter' }).getByRole('tab', { name });

/** Six tasks: 1 failed, 2 aborted, 3 in progress, the rest deployed. */
const mixedTasks = () => {
  const statuses = ['failed', 'aborted', 'in progress'];
  return buildTasks(6, index => ({ status: statuses[index - 1] ?? 'deployed' }));
};

test.describe('Recent filters', () => {
  test('a default view puts nothing in the URL and constrains nothing', async ({ page }) => {
    const api = await stubTasksApi(page, mixedTasks());

    await page.goto('/');
    await expect(viewLinks(page)).toHaveCount(6);

    await expect(page).toHaveURL(/\/tasks$/);
    for (const request of api.requests) {
      for (const filter of ['app', 'status', 'search', 'author']) {
        expect(request.has(filter), `the default view must not send ${filter}`).toBe(false);
      }
    }
  });

  test('the status tabs count every status, whichever one is selected', async ({ page }) => {
    await stubTasksApi(page, mixedTasks());
    const expectCounts = async () => {
      await expect(statusTab(page, 'All')).toHaveText(/\b6$/);
      await expect(statusTab(page, 'In progress')).toHaveText(/\b1$/);
      await expect(statusTab(page, 'Failed')).toHaveText(/\b2$/);
    };

    await page.goto('/tasks');
    await expectCounts();

    await statusTab(page, 'Failed').click();
    await expect(viewLinks(page)).toHaveCount(2);
    await expect(appCell(page, appName(2))).toBeVisible();
    await expect(statusTab(page, 'Failed')).toHaveAttribute('aria-selected', 'true');
    await expect.poll(() => searchParams(page)).toEqual({ status: 'failed' });
    await expectCounts();

    await statusTab(page, 'All').click();
    await expect(viewLinks(page)).toHaveCount(6);
    await expect.poll(() => searchParams(page)).toEqual({});
  });

  test('the tab counts follow the search', async ({ page }) => {
    await stubTasksApi(page, mixedTasks());

    await page.goto('/tasks');
    await searchBox(page).fill(appName(1));

    await expect(viewLinks(page)).toHaveCount(1);
    await expect(statusTab(page, 'All')).toHaveText(/\b1$/);
    await expect(statusTab(page, 'In progress')).toHaveText(/\b0$/);
    await expect(statusTab(page, 'Failed')).toHaveText(/\b1$/);
  });

  test('a shared link applies every filter it names, and Clear all drops them', async ({ page }) => {
    const api = await stubTasksApi(page, mixedTasks());

    await page.goto(`/tasks?status=failed&search=service&app=${appName(2)}`);

    await expect(viewLinks(page)).toHaveCount(1);
    await expect(appCell(page, appName(2))).toBeVisible();
    await expect(statusTab(page, 'Failed')).toHaveAttribute('aria-selected', 'true');
    await expect(searchBox(page)).toHaveValue('service');
    expect(requestedFilters(api, ['status', 'search', 'app'])).toContainEqual({
      status: 'failed',
      search: 'service',
      app: appName(2),
    });

    await page.getByRole('button', { name: 'Clear all' }).click();

    await expect(viewLinks(page)).toHaveCount(6);
    await expect(searchBox(page)).toHaveValue('');
    await expect.poll(() => searchParams(page)).toEqual({});
  });

  test('removing one chip keeps the other filters', async ({ page }) => {
    await stubTasksApi(page, mixedTasks());

    await page.goto(`/tasks?search=service&app=${appName(2)}`);
    await expect(viewLinks(page)).toHaveCount(1);

    await page.getByRole('button', { name: `Remove filter app ${appName(2)}` }).click();

    await expect(viewLinks(page)).toHaveCount(6);
    await expect.poll(() => searchParams(page)).toEqual({ search: 'service' });
  });

  // A remembered filter would silently hide the rest of the estate.
  test('a later visit starts unfiltered', async ({ page }) => {
    await stubTasksApi(page, mixedTasks());
    await page.goto(`/tasks?search=service&app=${appName(1)}`);
    await statusTab(page, 'Failed').click();
    await expect(page).toHaveURL(/status=failed/);

    await page.goto('/tasks');

    await expect(viewLinks(page)).toHaveCount(6);
    await expect(statusTab(page, 'All')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('button', { name: /Remove filter/ })).toHaveCount(0);
  });

  test('a search with no match offers to clear it', async ({ page }) => {
    await stubTasksApi(page, mixedTasks());

    await page.goto('/tasks?search=no-such-service');
    await expect(page.getByText('No tasks match the active filters')).toBeVisible();

    await page.getByRole('button', { name: 'Clear filters' }).click();

    await expect(viewLinks(page)).toHaveCount(6);
    await expect.poll(() => searchParams(page)).toEqual({});
  });
});

test.describe('History filters', () => {
  test('a shared link applies its application and dates', async ({ page }) => {
    const api = await stubTasksApi(page, buildTasks(3));
    const end = Math.floor(Date.now() / 1000);
    const start = end - 2 * 60 * 60;

    await page.goto(`/history?app=${appName(2)}&startDate=${start}&endDate=${end}`);

    await expect(viewLinks(page)).toHaveCount(1);
    await expect(appCell(page, appName(2))).toBeVisible();
    await expect(page.getByRole('button', { name: /Remove filter range/ })).toBeVisible();
    expect(requestedFilters(api, ['app', 'from_timestamp', 'to_timestamp'])).toContainEqual({
      app: appName(2),
      from_timestamp: String(start),
      to_timestamp: String(end),
    });
  });

  // A remembered link range would hide every newer deployment on later visits.
  test('changing the application on a linked page does not remember its dates', async ({ page }) => {
    await stubTasksApi(page, buildTasks(3));
    const end = Math.floor(Date.now() / 1000);
    await page.goto(`/history?startDate=${end - 2 * 60 * 60}&endDate=${end}`);
    await expect(viewLinks(page)).toHaveCount(3);

    await page.getByPlaceholder('Filter by app').click();
    await page.getByRole('option', { name: appName(2) }).click();
    await expect(viewLinks(page)).toHaveCount(1);
    await expect(page.getByRole('button', { name: /Remove filter range/ })).toBeVisible();

    await page.goto('/history');

    await expect(page.getByRole('button', { name: `Remove filter app ${appName(2)}` })).toBeVisible();
    await expect(page.getByRole('button', { name: /Remove filter range/ })).toHaveCount(0);
  });

  test('picked filters reach the URL and come back on a later visit until cleared', async ({ page }) => {
    const api = await stubTasksApi(page, buildTasks(3));
    await page.goto('/history');
    await expect(viewLinks(page)).toHaveCount(3);
    expect(searchParams(page)).toEqual({});

    await page.getByPlaceholder('Filter by app').click();
    await page.getByRole('option', { name: appName(2) }).click();
    await expect(viewLinks(page)).toHaveCount(1);
    await page.getByRole('button', { name: 'Last 24 hours' }).click();
    await page.getByRole('option', { name: 'Last 7 days' }).click();
    await page.getByRole('button', { name: 'Apply' }).click();
    await expect(page).toHaveURL(/startDate=\d+/);
    const picked = searchParams(page);
    expect(picked).toEqual({
      app: appName(2),
      startDate: expect.stringMatching(/^\d+$/),
      endDate: expect.stringMatching(/^\d+$/),
    });

    // Only what the later visit asks for counts below.
    api.requests.length = 0;
    await page.goto('/history');

    await expect(page.getByRole('button', { name: `Remove filter app ${appName(2)}` })).toBeVisible();
    await expect(page.getByRole('button', { name: /Remove filter range/ })).toBeVisible();
    await expect(viewLinks(page)).toHaveCount(1);
    expect(requestedFilters(api, ['app', 'from_timestamp', 'to_timestamp'])).toContainEqual({
      app: picked.app,
      from_timestamp: picked.startDate,
      to_timestamp: picked.endDate,
    });

    await page.getByRole('button', { name: 'Clear all' }).click();
    await expect(viewLinks(page)).toHaveCount(3);
    await page.goto('/history');

    await expect(viewLinks(page)).toHaveCount(3);
    await expect(page.getByRole('button', { name: /Remove filter/ })).toHaveCount(0);
  });
});
