import { expect, test, type Page } from '@playwright/test';
import { appCell, buildTasks, stubTasksApi, viewLinks, type TasksApi } from '../tasksApi';

const NEW_APP = 'just-arrived';

/** Adds a failed task on top, so both the table and the Failed count must move. */
const addFailedTask = (api: TasksApi): void => {
  const [arrived] = buildTasks(1, () => ({
    id: '00000000-0000-4000-8000-999999999999',
    app: NEW_APP,
    status: 'failed',
  }));
  api.tasks = [arrived, ...api.tasks];
};

const failedTab = (page: Page) => page.getByRole('tab', { name: /^Failed/ });

const pickInterval = async (page: Page, label: string): Promise<void> => {
  await page.getByRole('group', { name: 'Refresh control' }).getByRole('combobox').click();
  await page.getByRole('option', { name: label, exact: true }).click();
};

test('Refresh now updates the rows and the tab counts', async ({ page }) => {
  const api = await stubTasksApi(page, buildTasks(2));
  await page.goto('/tasks');
  await expect(viewLinks(page)).toHaveCount(2);
  await expect(failedTab(page)).toHaveText(/\b0$/);

  addFailedTask(api);
  await page.getByRole('button', { name: 'Refresh now' }).click();

  await expect(appCell(page, NEW_APP)).toBeVisible();
  await expect(failedTab(page)).toHaveText(/\b1$/);
});

test.describe('on a timer', () => {
  test.beforeEach(async ({ page }) => {
    await page.clock.install();
  });

  test('the list refreshes by itself, rows and tab counts alike', async ({ page }) => {
    const api = await stubTasksApi(page, buildTasks(2));
    await page.goto('/tasks');
    await expect(viewLinks(page)).toHaveCount(2);

    addFailedTask(api);
    await page.clock.runFor(31_000);

    await expect(appCell(page, NEW_APP)).toBeVisible();
    await expect(failedTab(page)).toHaveText(/\b1$/);
  });

  test('Off stops it, and the choice is remembered', async ({ page }) => {
    const api = await stubTasksApi(page, buildTasks(2));
    await page.goto('/tasks');
    await expect(viewLinks(page)).toHaveCount(2);
    await pickInterval(page, 'Off');

    await page.goto('/tasks');
    await expect(viewLinks(page)).toHaveCount(2);
    await expect(page.getByText('Paused', { exact: true })).toBeVisible();
    const requestsBefore = api.requests.length;
    await page.clock.runFor(10 * 60_000);

    expect(api.requests).toHaveLength(requestsBefore);
  });

  // A list that reshuffles under the cursor makes the reader click the wrong row.
  test('it waits while the pointer is over the table', async ({ page }) => {
    const api = await stubTasksApi(page, buildTasks(2));
    await page.goto('/tasks');
    await viewLinks(page).first().hover();
    await expect(page.getByText(/\(paused\)$/)).toBeVisible();
    const requestsBefore = api.requests.length;

    await page.clock.runFor(2 * 60_000);
    expect(api.requests).toHaveLength(requestsBefore);

    await page.mouse.move(0, 0);
    await expect(page.getByText(/\(paused\)$/)).toHaveCount(0);
    await page.clock.runFor(31_000);
    await expect.poll(() => api.requests.length).toBeGreaterThan(requestsBefore);
  });

  test('an open task follows its rollout to the end', async ({ page }) => {
    const [running] = buildTasks(1, () => ({ status: 'in progress' }));
    const api = await stubTasksApi(page, [running]);
    await page.goto(`/task/${running.id}`);
    await expect(page.getByText(/running for/)).toBeVisible();

    api.tasks = [{ ...running, status: 'deployed' }];
    await page.clock.runFor(11_000);

    await expect(page.getByText(/deployed after/)).toBeVisible();
  });
});
