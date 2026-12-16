import { expect, test, type Page } from '@playwright/test';
import { appCell, appName, buildTasks, stubTasksApi, viewLinks } from '../tasksApi';

const TOTAL = 60;

const rowsPerPage = (page: Page) => page.getByRole('combobox', { name: /Rows per page/ });

/** Either dash: the range separator is typography, not behaviour. */
const expectRange = (page: Page, from: number, to: number): Promise<void> =>
  expect(page.getByText(new RegExp(`^${from}[-–]${to} of ${TOTAL}$`))).toBeVisible();

const pickPageSize = async (page: Page, size: number): Promise<void> => {
  await rowsPerPage(page).click();
  await page.getByRole('option', { name: String(size), exact: true }).click();
};

/** Opens the first listed task and steps back through its Back button. */
const viewAndBack = async (page: Page): Promise<void> => {
  await viewLinks(page).first().click();
  await expect(page.getByRole('button', { name: /copy task id/i })).toBeVisible();
  await page.getByRole('button', { name: 'Back', exact: true }).click();
};

for (const { list, path } of [
  { list: 'Recent', path: '/tasks' },
  { list: 'History', path: '/history' },
]) {
  test.describe(`${list} paging`, () => {
    test('the page controls walk the whole list', async ({ page }) => {
      await stubTasksApi(page, buildTasks(TOTAL));

      await page.goto(path);
      await expectRange(page, 1, 25);
      await expect(viewLinks(page)).toHaveCount(25);
      await expect(appCell(page, appName(1))).toBeVisible();

      await page.getByRole('button', { name: 'Go to next page' }).click();
      await expectRange(page, 26, 50);
      await expect(appCell(page, appName(26))).toBeVisible();
      await expect(appCell(page, appName(1))).toHaveCount(0);

      await page.getByRole('button', { name: 'Go to next page' }).click();
      await expectRange(page, 51, 60);
      await expect(viewLinks(page)).toHaveCount(10);

      await page.getByRole('button', { name: 'Go to previous page' }).click();
      await expectRange(page, 26, 50);
    });

    test('Back from a task returns to the same page and page size', async ({ page }) => {
      await stubTasksApi(page, buildTasks(TOTAL));
      await page.goto(path);
      await expectRange(page, 1, 25);
      await pickPageSize(page, 10);
      await expectRange(page, 1, 10);
      await page.getByRole('button', { name: 'Go to next page' }).click();
      await expectRange(page, 11, 20);
      await expect(appCell(page, appName(11))).toBeVisible();

      await viewAndBack(page);

      await expect(page).toHaveURL(url => url.pathname === path);
      await expectRange(page, 11, 20);
      await expect(appCell(page, appName(11))).toBeVisible();
      await expect(viewLinks(page)).toHaveCount(10);
      await expect(rowsPerPage(page)).toHaveText('10');
    });

    test('the page size is remembered on a later visit', async ({ page }) => {
      await stubTasksApi(page, buildTasks(TOTAL));
      await page.goto(path);
      await expectRange(page, 1, 25);
      await pickPageSize(page, 50);
      await expectRange(page, 1, 50);

      await page.goto(path);

      await expectRange(page, 1, 50);
      await expect(viewLinks(page)).toHaveCount(50);
    });
  });
}

// Otherwise a filter matching fewer rows than the current offset shows an empty page.
test('changing a filter returns to the first page', async ({ page }) => {
  await stubTasksApi(page, buildTasks(TOTAL, index => (index <= 5 ? { status: 'failed' } : {})));
  await page.goto('/tasks');
  await page.getByRole('button', { name: 'Go to next page' }).click();
  await expectRange(page, 26, 50);

  await page.getByRole('tab', { name: /^Failed/ }).click();

  await expect(viewLinks(page)).toHaveCount(5);
  await expect(appCell(page, appName(1))).toBeVisible();
});

test('switching back to an earlier filter does not restore its old page', async ({ page }) => {
  await stubTasksApi(page, buildTasks(TOTAL, index => (index <= 5 ? { status: 'failed' } : {})));
  await page.goto('/tasks');
  await page.getByRole('button', { name: 'Go to next page' }).click();
  await expectRange(page, 26, 50);

  await page.getByRole('tab', { name: /^Failed/ }).click();
  await expect(viewLinks(page)).toHaveCount(5);
  await page.getByRole('tab', { name: /^All/ }).click();

  await expectRange(page, 1, 25);
});

test('Back from a task returns to the History filters and page', async ({ page }) => {
  await stubTasksApi(page, buildTasks(TOTAL, () => ({ app: 'checkout' })));
  const end = Math.floor(Date.now() / 1000);
  await page.goto(`/history?app=checkout&startDate=${end - 24 * 60 * 60}&endDate=${end}`);
  await expectRange(page, 1, 25);
  await page.getByRole('button', { name: 'Go to next page' }).click();
  await expectRange(page, 26, 50);
  const before = page.url();

  await viewAndBack(page);

  await expectRange(page, 26, 50);
  await expect(page).toHaveURL(before);
  await expect(page.getByRole('button', { name: 'Remove filter app checkout' })).toBeVisible();
  await expect(page.getByRole('button', { name: /Remove filter range/ })).toBeVisible();
});

// Tasks age out of Recent's 24-hour window, so a refresh can leave the reader
// past the last page; an empty page there would read as "no tasks".
test('a list that shrinks under the reader starts over on page 1', async ({ page }) => {
  const api = await stubTasksApi(page, buildTasks(TOTAL));
  await page.goto('/tasks');
  await page.getByRole('button', { name: 'Go to page 3' }).click();
  await expectRange(page, 51, 60);

  api.tasks = api.tasks.slice(0, 30);
  await page.getByRole('button', { name: 'Refresh now' }).click();

  await expect(page.getByText(/^1[-–]25 of 30$/)).toBeVisible();
  await expect(appCell(page, appName(1))).toBeVisible();
});
