import { expect, test, type Page } from '@playwright/test';
import { expectAppLoaded, seedTask, waitForDeployed } from '../helpers';

/**
 * Any request off the server's own origin tells a third party who uses this
 * deployment and when, so the UI must be complete without one. Requests the
 * content security policy blocks are recorded too.
 *
 * @returns the off-origin URLs, filled in as the page makes requests.
 */
const recordExternalRequests = (page: Page, baseURL: string): string[] => {
  const ownHost = new URL(baseURL).host;
  const external: string[] = [];
  const record = (address: string) => {
    const url = new URL(address);
    if (/^(https?|wss?):$/.test(url.protocol) && url.host !== ownHost) {
      external.push(address);
    }
  };
  page.on('request', request => record(request.url()));
  // Playwright reports websockets separately from requests.
  page.on('websocket', socket => record(socket.url()));
  return external;
};

test('no page of the UI requests anything outside its own origin', async ({ page, request, baseURL }) => {
  const id = await seedTask(request, 'no-external-requests');
  await waitForDeployed(request, id);
  const external = recordExternalRequests(page, baseURL!);

  for (const path of ['/', '/tasks', '/history', '/overview', `/task/${id}`, '/app-tokens']) {
    await page.goto(path, { waitUntil: 'networkidle' });
    await expectAppLoaded(page);
    expect(external, `requests made by ${path}`).toEqual([]);
  }
});

test('the swagger page requests nothing outside its own origin', async ({ page, baseURL }) => {
  const external = recordExternalRequests(page, baseURL!);

  await page.goto('/swagger/', { waitUntil: 'networkidle' });

  await expect(page.getByRole('heading', { name: 'Argo-Watcher API' })).toBeVisible();
  expect(external).toEqual([]);
});

test('the bundled fonts load under the content security policy', async ({ page }) => {
  await page.goto('/');

  // Every declared subset is requested, because a font small enough for the bundler to
  // inline as a data: URL is one the policy blocks.
  const fonts = await page.evaluate(async () => {
    const faces = [...document.fonts];
    await Promise.allSettled(faces.map(face => face.load()));
    const name = (face: FontFace) => `${face.family.replaceAll('"', '')} ${face.weight}`;
    return {
      declared: [...new Set(faces.map(name))].sort(),
      failed: faces.filter(face => face.status !== 'loaded').map(face => `${name(face)} ${face.unicodeRange}`),
    };
  });

  expect(fonts).toEqual({
    declared: ['IBM Plex Sans 400', 'IBM Plex Sans 500', 'IBM Plex Sans 600', 'JetBrains Mono 400', 'JetBrains Mono 500'],
    failed: [],
  });
});
