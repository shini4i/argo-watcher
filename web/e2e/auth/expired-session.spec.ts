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
