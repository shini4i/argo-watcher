import { expect, test } from '@playwright/test';
import { expectAppLoaded, KEYCLOAK_ORIGIN, mintToken, seedTask, signIn, waitForDeployed } from '../helpers';

/**
 * The only flow that proves the author on the resulting task comes from the
 * real OIDC identity — component tests stub both the HTTP client and the
 * identity, so neither the token nor the author is real there.
 */
test('a rollback carries the signed-in identity and the settings of the original task', async ({ page, request }) => {
  const id = await seedTask(request, 'rollback-source', { timeout: 3600, refresh: false });
  await waitForDeployed(request, id);

  await page.goto(`/task/${id}`);
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  await signIn(page);

  await page.getByRole('button', { name: 'Deploy this version again' }).click();
  await expect(page.getByRole('heading', { name: 'Roll back to this version?' })).toBeVisible();

  // Scope the check below to tasks created from here on. The servers keep their
  // in-memory state across CI retries, so an unscoped search would find the task
  // a previous attempt already created and pass without this click doing anything.
  // Minus one second because task timestamps are whole seconds and the filter's
  // lower bound is exclusive, which would otherwise drop a same-second task.
  const since = Math.floor(Date.now() / 1000) - 1;
  await page.getByRole('button', { name: 'Roll back' }).click();

  await expectAppLoaded(page);
  await expect(page).toHaveURL(/\/tasks(\?|$)/);

  const token = await mintToken(request);
  await expect
    .poll(
      async () => {
        const response = await request.get(`/api/v1/tasks?from_timestamp=${since}`, {
          headers: { 'Oidc-Authorization': `Bearer ${token}` },
        });
        const body = (await response.json()) as {
          tasks?: { author?: string; timeout?: number; refresh?: boolean }[];
        };
        return (body.tasks ?? []).map(({ author, timeout, refresh }) => ({ author, timeout, refresh }));
      },
      { message: 'the rollback must repeat the settings under the signed-in user' },
    )
    .toContainEqual({ author: 'priv-user@example.com', timeout: 3600, refresh: false });
});
