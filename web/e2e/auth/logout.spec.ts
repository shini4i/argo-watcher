import { expect, test } from '@playwright/test';
import { expectAppLoaded, KEYCLOAK_ORIGIN, signIn } from '../helpers';

/**
 * The token lives in memory only, so a local-only sign-out would be undone by the
 * next silent SSO login — only a real provider proves the session actually ended.
 */
test('the account card signs the user out at the provider', async ({ page }) => {
  await page.goto('/');
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  await signIn(page);
  await expectAppLoaded(page);

  await page.getByRole('button', { name: 'Open configuration drawer' }).click();
  // The account card is the drawer's only menu trigger; its label is the display
  // name the provider issues, which is not this spec's subject.
  await page.locator('[aria-haspopup="menu"]').click();
  const signOut = page.waitForRequest(/\/protocol\/openid-connect\/logout\?/);
  await page.getByRole('menuitem', { name: 'Log out' }).click();
  expect(new URL((await signOut).url()).searchParams.get('id_token_hint')).toBeTruthy();

  // A provider may still ask to confirm, so accept the prompt when it appears.
  await page.waitForURL(url => url.href.startsWith(KEYCLOAK_ORIGIN));
  const confirm = page.getByRole('button', { name: /log ?out/i });
  if (await confirm.isVisible().catch(() => false)) {
    await confirm.click();
  }

  // No session left: the app bounces the returning browser back to the login form.
  await expect(page.locator('#kc-form-login')).toBeVisible({ timeout: 15_000 });
});
