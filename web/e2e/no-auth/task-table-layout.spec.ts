import { expect, test } from '@playwright/test';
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
