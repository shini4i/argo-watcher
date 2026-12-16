import { expect, test } from '@playwright/test';
import {
  expectAppLoaded,
  expectOnApp,
  KEYCLOAK_ORIGIN,
  seedTask,
  signIn,
  waitForDeployed,
} from '../helpers';
import { viewLinks } from '../tasksApi';

// The reader must reach the login form and be able to come back, not stop on an error panel.
test('a session rejected mid-visit leads to the login form, and signing in recovers', async ({
  page,
  request,
}) => {
  const id = await seedTask(request, 'expired-session');
  await waitForDeployed(request, id);

  await page.goto('/');
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  await signIn(page);
  // Both list requests must be answered first, or the rejection below lands on the initial load.
  await expect(viewLinks(page).first()).toBeVisible();
  await expect(page.getByLabel('count unavailable')).toHaveCount(0);

  // Once only: a refresh sends two list requests, and a second 401 arriving mid-sign-out starts
  // a sign-in that competes with it.
  await page.route(
    url => url.pathname === '/api/v1/tasks',
    route => route.fulfill({ status: 401, json: { status: 'unauthorized' } }),
    { times: 1 },
  );
  await page.getByRole('button', { name: 'Refresh now' }).click();

  // Whether the provider asks to confirm the sign-out depends on the hint it
  // received, so accept the prompt when it appears rather than requiring it.
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  const loginForm = page.locator('#kc-form-login');
  const confirm = page.getByRole('button', { name: /log ?out/i });
  await expect(loginForm.or(confirm)).toBeVisible();
  if (await confirm.isVisible()) {
    await confirm.click();
  }

  await signIn(page);
  await expectAppLoaded(page);
  expectOnApp(page);
});

// No read fails here: the browser's clock alone expires the token, so only navigation can notice.
test('a session that expires in the browser is renewed by the next move to another page', async ({
  page,
  request,
}) => {
  const id = await seedTask(request, 'expired-session-navigation');
  await waitForDeployed(request, id);

  // A finished task's page, because the task lists auto-refresh every query, which
  // would re-check the session without any move.
  await page.clock.install();
  await page.goto(`/task/${id}`);
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  await signIn(page);
  await expect(page.getByRole('button', { name: /copy task id/i })).toHaveText(id);

  let leftBeforeMoving: string | null = null;
  page.on('request', request => {
    if (
      leftBeforeMoving === null &&
      request.isNavigationRequest() &&
      request.frame() === page.mainFrame() &&
      request.url().startsWith(KEYCLOAK_ORIGIN)
    ) {
      leftBeforeMoving = request.url();
    }
  });

  // Refused so a silent renewal cannot replace the token before it expires.
  await page.route(/\/protocol\/openid-connect\/token$/, route => route.abort());
  // The realm keeps Keycloak's default five-minute access token.
  await page.clock.fastForward('06:00');
  await page.unroute(/\/protocol\/openid-connect\/token$/);

  await expectAppLoaded(page);
  expect(leftBeforeMoving, 'nothing but the move may start the sign-in').toBeNull();

  const toProvider = page.waitForRequest(
    request =>
      request.isNavigationRequest() &&
      request.frame() === page.mainFrame() &&
      request.url().startsWith(KEYCLOAK_ORIGIN),
  );
  // Overview, because react-admin's List would run a session check of its own on Recent or History.
  await page.getByRole('link', { name: 'Overview' }).click();
  await toProvider;

  // The provider's session is still live, so it returns the browser without a login form.
  await page.waitForURL(url => !url.href.startsWith(KEYCLOAK_ORIGIN) && url.pathname === '/overview');
  await expectAppLoaded(page);
});

// The task page reads through its own query hook, so a refusal there must sign out too.
test('a session rejected on a task page leads to the login form, and signing in recovers', async ({
  page,
  request,
}) => {
  const id = await seedTask(request, 'expired-session-task');
  await waitForDeployed(request, id);

  await page.goto(`/task/${id}`);
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  await signIn(page);
  await expect(page.getByRole('button', { name: /copy task id/i })).toHaveText(id);

  await page.route(
    url => url.pathname === `/api/v1/tasks/${id}`,
    route => route.fulfill({ status: 401, json: { status: 'unauthorized' } }),
    { times: 1 },
  );
  await page.getByRole('button', { name: 'Refresh' }).click();

  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  const loginForm = page.locator('#kc-form-login');
  const confirm = page.getByRole('button', { name: /log ?out/i });
  await expect(loginForm.or(confirm)).toBeVisible();
  if (await confirm.isVisible()) {
    await confirm.click();
  }

  await signIn(page);
  await expectAppLoaded(page);
  expectOnApp(page);
});
