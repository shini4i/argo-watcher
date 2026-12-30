import { expect, type Request, test } from '@playwright/test';
import {
  expectAppLoaded,
  expectOnApp,
  KEYCLOAK_ORIGIN,
  seedTask,
  signIn,
  waitForDeployed,
} from '../helpers';
import { viewLinks } from '../tasksApi';

const TOKEN_ENDPOINT = /\/protocol\/openid-connect\/token$/;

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

  // Every read, because one refusal alone is recovered from by renewing the token.
  const taskList = (url: URL) => url.pathname === '/api/v1/tasks';
  await page.route(taskList, route =>
    route.fulfill({ status: 401, json: { status: 'unauthorized' } }),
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

  await page.unroute(taskList);
  await signIn(page);
  await expectAppLoaded(page);
  expectOnApp(page);
});

// A token refused once is replaced in place, so the reader never leaves the page.
test('a single refused read renews the token without leaving the page', async ({
  page,
  request,
}) => {
  const id = await seedTask(request, 'renewed-session');
  await waitForDeployed(request, id);

  await page.goto(`/task/${id}`);
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  await signIn(page);
  await expect(page.getByRole('button', { name: /copy task id/i })).toHaveText(id);

  let leftThePage = false;
  page.on('request', sent => {
    leftThePage ||= sent.isNavigationRequest() && sent.frame() === page.mainFrame();
  });
  await page.route(
    url => url.pathname === `/api/v1/tasks/${id}`,
    route => route.fulfill({ status: 401, json: { status: 'unauthorized' } }),
    { times: 1 },
  );
  const renewal = page.waitForResponse(TOKEN_ENDPOINT);
  const repeated = page.waitForResponse(
    response => response.url().endsWith(`/api/v1/tasks/${id}`) && response.ok(),
  );
  await page.getByRole('button', { name: 'Refresh' }).click();

  expect((await renewal).ok()).toBe(true);
  await repeated;
  expect(leftThePage).toBe(false);
  await expect(page.getByRole('button', { name: /copy task id/i })).toHaveText(id);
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

  // Only the renewal is refused; the sign-in's own code exchange must work.
  const isRenewal = (sent: Request) => sent.postData()?.includes('grant_type=refresh_token') ?? false;
  await page.route(TOKEN_ENDPOINT, route =>
    isRenewal(route.request()) ? route.abort() : route.continue(),
  );
  const renewalFailed = page.waitForEvent('requestfailed', isRenewal);
  // The realm keeps Keycloak's default five-minute access token.
  await page.clock.fastForward('06:00');
  await renewalFailed;

  await expectAppLoaded(page);
  expect(leftBeforeMoving, 'nothing but the move may start the sign-in').toBeNull();

  const toProvider = page.waitForRequest(
    request =>
      request.isNavigationRequest() &&
      request.frame() === page.mainFrame() &&
      request.url().startsWith(KEYCLOAK_ORIGIN),
  );
  const signedIn = page.waitForResponse(
    response => TOKEN_ENDPOINT.test(response.url()) && !isRenewal(response.request()) && response.ok(),
  );
  await page.getByRole('link', { name: 'Overview' }).click();
  await toProvider;
  await signedIn;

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

  const taskRead = (url: URL) => url.pathname === `/api/v1/tasks/${id}`;
  await page.route(taskRead, route =>
    route.fulfill({ status: 401, json: { status: 'unauthorized' } }),
  );
  await page.getByRole('button', { name: 'Refresh' }).click();

  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  const loginForm = page.locator('#kc-form-login');
  const confirm = page.getByRole('button', { name: /log ?out/i });
  await expect(loginForm.or(confirm)).toBeVisible();
  if (await confirm.isVisible()) {
    await confirm.click();
  }

  await page.unroute(taskRead);
  await signIn(page);
  await expectAppLoaded(page);
  expectOnApp(page);
});

// The overview has a read of its own, which must save the session like the task pages do.
test('a refused overview read renews the token and repeats the read', async ({ page }) => {
  const isSummary = (url: string) => new URL(url).pathname === '/api/v1/apps/summary';
  await page.goto('/overview');
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  // The first read must be answered before the refusal below is armed, or it takes it.
  const firstRead = page.waitForResponse(response => isSummary(response.url()) && response.ok());
  await signIn(page);
  await firstRead;

  await page.route(
    url => isSummary(url.href),
    route => route.fulfill({ status: 401, json: { status: 'unauthorized' } }),
    { times: 1 },
  );
  const renewal = page.waitForResponse(TOKEN_ENDPOINT);
  const repeated = page.waitForResponse(response => isSummary(response.url()) && response.ok());
  await page.getByRole('tab', { name: '7 d' }).click();

  expect((await renewal).ok()).toBe(true);
  await repeated;
  await expect(page.getByRole('button', { name: 'Retry' })).toHaveCount(0);
  expectOnApp(page);
});
