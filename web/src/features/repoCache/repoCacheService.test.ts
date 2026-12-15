import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { purgeRepoCache } from './repoCacheService';

vi.mock('../../auth/tokenStore', () => ({
  getAccessToken: () => 'token-abc',
}));

const mockFetch = vi.fn();

const jsonResponse = (body: unknown, status: number) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

describe('purgeRepoCache', () => {
  beforeEach(() => {
    mockFetch.mockReset();
    vi.stubGlobal('fetch', mockFetch);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('sends DELETE and returns the number of removed repositories', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ removed: 3 }, 200));

    await expect(purgeRepoCache()).resolves.toBe(3);
    const [url, init] = mockFetch.mock.calls[0];
    expect(url).toBe('/api/v1/repo-cache');
    expect(init?.method).toBe('DELETE');
  });

  // The body is the one the server sends with a 409 (handlers_repo_cache.go).
  it('rejects with the reason the server refused the purge', async () => {
    mockFetch.mockResolvedValue(
      jsonResponse(
        { status: 'purge refused: deployments are in progress', error: 'deployments are in progress' },
        409,
      ),
    );

    await expect(purgeRepoCache()).rejects.toThrow('purge refused: deployments are in progress');
  });
});
