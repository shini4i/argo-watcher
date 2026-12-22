import { expect, test } from '@playwright/test';
import { buildTasks, stubTasksApi, viewLinks } from '../tasksApi';

const SERVER_ERROR = 'The Argo Watcher server returned an error';

for (const { list, path, emptyTitle } of [
  { list: 'Recent', path: '/tasks', emptyTitle: 'No recent tasks so far…' },
  { list: 'History', path: '/history', emptyTitle: 'No deployments in the last 24 hours' },
]) {
  test.describe(`${list} read states`, () => {
    test('an empty list says so', async ({ page }) => {
      await stubTasksApi(page, []);

      await page.goto(path);

      await expect(page.getByText(emptyTitle)).toBeVisible();
      await expect(page.getByText(SERVER_ERROR)).toHaveCount(0);
    });

    test('a pending list shows a placeholder table, not the empty state', async ({ page }) => {
      const api = await stubTasksApi(page, buildTasks(2));
      let release = () => {};
      api.gate = new Promise(resolve => {
        release = resolve;
      });

      await page.goto(path);
      await expect(page.getByRole('table')).toBeVisible();
      await expect(viewLinks(page)).toHaveCount(0);
      await expect(page.getByText(emptyTitle)).toHaveCount(0);

      release();
      await expect(viewLinks(page)).toHaveCount(2);
    });

    test('a failed list shows the error, never the empty state, and Retry recovers', async ({ page }) => {
      const api = await stubTasksApi(page, buildTasks(2));
      api.failure = { status: 500, body: { error: 'database exploded' } };

      await page.goto(path);
      await expect(page.getByText(SERVER_ERROR)).toBeVisible();
      await expect(page.getByText('database exploded (HTTP 500)')).toBeVisible();
      await expect(page.getByText(emptyTitle)).toHaveCount(0);

      api.failure = null;
      await page.getByRole('button', { name: 'Retry' }).click();

      await expect(viewLinks(page)).toHaveCount(2);
      await expect(page.getByText(SERVER_ERROR)).toHaveCount(0);
    });

    // The server answers 200 with an `error` field when its database is unreachable.
    test('an unreadable database is reported as a failure, not as an empty list', async ({ page }) => {
      const api = await stubTasksApi(page, []);
      api.failure = { status: 200, body: { tasks: null, error: 'failed to read tasks' } };

      await page.goto(path);

      await expect(page.getByText('The Argo Watcher server reported an error')).toBeVisible();
      await expect(page.getByText(emptyTitle)).toHaveCount(0);
    });
  });
}

test('auto-refresh resumes when a filter empties the table under the pointer', async ({ page }) => {
  await stubTasksApi(page, buildTasks(2));
  await page.goto('/tasks');
  await viewLinks(page).first().hover();
  await expect(page.getByText(/^Live · .*\(paused\)$/)).toBeVisible();

  await page.keyboard.press('f');

  await expect(viewLinks(page)).toHaveCount(0);
  await expect(page.getByText(/^Live · \d+s$/)).toBeVisible();
});

test('a failed refresh keeps the rows already on screen', async ({ page }) => {
  const api = await stubTasksApi(page, buildTasks(2));
  await page.goto('/tasks');
  await expect(viewLinks(page)).toHaveCount(2);

  api.failure = { status: 500, body: { error: 'database exploded' } };
  await page.getByRole('button', { name: 'Refresh now' }).click();

  // The toast is what proves the failure landed before the rows are checked.
  await expect(page.getByRole('alert').filter({ hasText: 'database exploded' })).toBeVisible();
  await expect(viewLinks(page)).toHaveCount(2);
});

test('the tab counts never claim zero while they are unknown', async ({ page }) => {
  const api = await stubTasksApi(page, []);
  api.failure = { status: 500 };

  await page.goto('/tasks');
  await expect(page.getByText(SERVER_ERROR)).toBeVisible();

  await expect(page.getByLabel('count unavailable')).toHaveCount(3);
});

test.describe('task page', () => {
  const [task] = buildTasks(1);

  test('an unknown task is reported as not found', async ({ page }) => {
    await stubTasksApi(page, []);

    await page.goto(`/task/${task.id}`);

    await expect(page.getByText('Task not found')).toBeVisible();
  });

  test('a failed read is reported as a failure, not as a missing task', async ({ page }) => {
    await page.route(`**/api/v1/tasks/${task.id}`, route =>
      route.fulfill({ status: 500, json: { error: 'database exploded' } }),
    );

    await page.goto(`/task/${task.id}`);

    await expect(page.getByRole('heading', { name: SERVER_ERROR })).toBeVisible();
    await expect(page.getByText('Task not found')).toHaveCount(0);
  });

  // Following it would hand the access token to whatever host the redirect names.
  test('a redirected read is refused and reported as a failure', async ({ page }) => {
    const target = '/redirect-target';
    const requested = new Set<string>();
    page.on('request', request => requested.add(new URL(request.url()).pathname));
    await page.route(`**/api/v1/tasks/${task.id}`, route =>
      route.fulfill({ status: 302, headers: { Location: target } }),
    );

    await page.goto(`/task/${task.id}`);

    await expect(page.getByText('Network error')).toBeVisible();
    expect(requested).toContain(`/api/v1/tasks/${task.id}`);
    expect(requested).not.toContain(target);
  });
});

test.describe('overview', () => {
  const isSummary = (url: URL) => url.pathname === '/api/v1/apps/summary';

  test('an empty window says so', async ({ page }) => {
    await page.route(isSummary, route => route.fulfill({ json: { apps: [], total_apps: 0 } }));

    await page.goto('/overview');

    await expect(page.getByText('No deployments in this window')).toBeVisible();
  });

  test('a failed summary shows the error instead of zeros, and Retry recovers', async ({ page }) => {
    let failing = true;
    await page.route(isSummary, route =>
      failing
        ? route.fulfill({ status: 500, json: { error: 'database exploded' } })
        : route.fulfill({ json: { apps: [], total_apps: 0 } }),
    );

    await page.goto('/overview');
    await expect(page.getByText(SERVER_ERROR)).toBeVisible();
    await expect(page.getByText('Deployed', { exact: true })).toHaveCount(0);

    failing = false;
    await page.getByRole('button', { name: 'Retry' }).click();

    await expect(page.getByText('Deployed', { exact: true })).toBeVisible();
    await expect(page.getByText(SERVER_ERROR)).toHaveCount(0);
  });
});
