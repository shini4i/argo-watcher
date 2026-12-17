import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import { seedTask, waitForDeployed } from '../helpers';

/**
 * @description The task table's header rule. jsdom paints nothing and runs no
 * layout, so the unit tests can only assert declared CSS — that the rule
 * actually renders, and renders once, is measurable here and nowhere else.
 */

/** Wide enough that the header sticks and the rule spans several columns. */
const WIDE_VIEWPORT = { width: 2065, height: 900 };

test('the header rule survives the header sticking to the top', async ({ page, request }) => {
  const id = await seedTask(request, 'layout-header-rule');
  await waitForDeployed(request, id);

  await page.setViewportSize(WIDE_VIEWPORT);
  await page.goto('/');
  await expect(page.getByRole('columnheader', { name: 'Application' })).toBeVisible();

  const header = await page.getByRole('columnheader').evaluateAll(cells =>
    cells.map(el => {
      const style = getComputedStyle(el);
      return { shadow: style.boxShadow, border: style.borderBottomWidth, position: style.position };
    }),
  );

  expect(header.length).toBeGreaterThan(1);
  for (const cell of header) {
    // A collapsed border is painted by the table, which a sticky cell cannot
    // carry with it, leaving the rule drawn across one column only.
    expect(cell.position).toBe('sticky');
    expect(cell.border).toBe('0px');
    expect(cell.shadow).not.toBe('none');
  }

  // A shadow does not collapse with the first row's top border the way the old
  // border did, so leaving both in place stacks them into a 2px rule.
  const firstRowBorder = await page
    .locator('tbody tr')
    .first()
    .evaluate(el => getComputedStyle(el).borderTopWidth);
  expect(firstRowBorder).toBe('0px');
});

test('no row navigates on click — only the View button does', async ({ page, request }) => {
  const author = 'layout-row-inert';
  const id = await seedTask(request, author);
  await waitForDeployed(request, id);

  await page.goto('/');
  await expect(page.getByRole('columnheader', { name: 'Application' })).toBeVisible();

  // Recording navigations beats polling the URL: polling an unchanged value
  // passes on its first sample, racing any navigation the click may still start.
  const navigations: string[] = [];
  page.on('framenavigated', frame => navigations.push(frame.url()));

  // Neither the header row nor a task row may act as a link.
  await page.getByRole('columnheader', { name: 'Author' }).click();
  await page.getByRole('cell', { name: author, exact: true }).first().click();

  // Exact: a substring match also hits the top bar's Overview link.
  await page.getByRole('link', { name: 'View', exact: true }).first().click();
  await expect
    .poll(() => new URL(page.url()).pathname)
    .toMatch(/^\/task\/[0-9a-f-]{36}$/);

  // The View click is the only navigation the test performs, so a total of one
  // is also what proves the two clicks above navigated nowhere. Waiting on this
  // count beats sleeping after those clicks to see whether anything happened.
  expect(
    navigations,
    'the View link must navigate exactly once, and the header and row clicks not at all',
  ).toHaveLength(1);
});

/** How far the page itself can scroll sideways, in px. */
const pageOverflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

const SYNC_FAILURE = `Sync operation message: ${'one or more objects failed to apply, '.repeat(20)}`;

/**
 * Opens a list at `width` with every task failed, since the reason panel can widen the table.
 * The mock Argo CD only reports success, so the failure is injected into the response.
 */
const openFailedList = async (page: Page, request: APIRequestContext, path: string, width: number) => {
  const id = await seedTask(request, 'layout-narrow');
  await waitForDeployed(request, id);
  await page.route('**/api/v1/tasks?*', async route => {
    const response = await route.fetch();
    const body = (await response.json()) as { tasks?: Record<string, unknown>[] };
    const tasks = body.tasks?.map(task => ({ ...task, status: 'failed', status_reason: SYNC_FAILURE }));
    await route.fulfill({ response, json: { ...body, tasks } });
  });
  await page.setViewportSize({ width, height: 900 });
  await page.goto(path);
  await expect(page.getByRole('button', { name: 'Copy reason' }).first()).toBeVisible();
};

for (const path of ['/', '/history']) {
  for (const width of [1106, 1280, 1366, 1440, 1536, 1600, 1703, 1704]) {
    test(`${path} fits a ${width}px window without sideways scrolling`, async ({ page, request }) => {
      await openFailedList(page, request, path, width);

      expect(await pageOverflow(page)).toBe(0);
      const view = (await page.getByRole('link', { name: 'View', exact: true }).first().boundingBox())!;
      expect(view.x + view.width).toBeLessThanOrEqual(width);

      // The cells must fill the row: a panel spanning more columns than are
      // shown would leave an empty strip after the last one.
      const gap = await page.getByRole('table').evaluate(table => {
        const last = table.querySelector('thead th:last-child')!;
        return table.getBoundingClientRect().right - last.getBoundingClientRect().right;
      });
      expect(Math.abs(gap)).toBeLessThanOrEqual(1);
    });
  }

  for (const width of [1105, 768]) {
    test(`${path} scrolls inside the table at ${width}px, not the page`, async ({ page, request }) => {
      await openFailedList(page, request, path, width);

      expect(await pageOverflow(page)).toBe(0);
      // Scrolling into view also works on a hidden overflow, which a reader cannot scroll.
      const box = page.getByRole('table').locator('..');
      await expect(box).toHaveCSS('overflow-x', 'auto');
      const view = page.getByRole('link', { name: 'View', exact: true }).first();
      await view.scrollIntoViewIfNeeded();
      const button = (await view.boundingBox())!;
      expect(button.x + button.width).toBeLessThanOrEqual(width);
      expect(await pageOverflow(page)).toBe(0);
    });
  }
}

test('the header still sticks to the page at a laptop width', async ({ page, request }) => {
  await openFailedList(page, request, '/', 1280);
  // Short enough that the list scrolls whatever the number of seeded tasks.
  await page.setViewportSize({ width: 1280, height: 200 });
  const header = page.getByRole('columnheader', { name: 'Application' });
  const start = (await header.boundingBox())!.y;
  await page.evaluate(offset => window.scrollTo(0, offset), start + 20);
  await expect.poll(async () => Math.round((await header.boundingBox())!.y)).toBe(0);
});
