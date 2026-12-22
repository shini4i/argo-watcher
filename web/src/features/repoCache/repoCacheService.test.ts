import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getRepoCacheUsage, purgeRepoCache } from './repoCacheService';

vi.mock('../../auth/tokenStore', () => ({
  getAccessToken: () => 'token-abc',
  getTokenVersion: () => 1,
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

describe('getRepoCacheUsage', () => {
  beforeEach(() => {
    mockFetch.mockReset();
    vi.stubGlobal('fetch', mockFetch);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('reads the usage of this replica', async () => {
    const usage = { total_bytes: 1000, used_bytes: 400, available_bytes: 550, repos: 2 };
    mockFetch.mockResolvedValue(jsonResponse(usage, 200));

    await expect(getRepoCacheUsage()).resolves.toEqual(usage);
    const [url, init] = mockFetch.mock.calls[0];
    expect(url).toBe('/api/v1/repo-cache');
    expect(init?.method ?? 'GET').toBe('GET');
  });

  it('rejects when the server cannot read the volume', async () => {
    mockFetch.mockResolvedValue(
      jsonResponse({ status: 'failed to read the repository cache usage', error: 'internal error' }, 500),
    );

    await expect(getRepoCacheUsage()).rejects.toThrow();
  });
});

describe('getRepoCacheUsage without a body', () => {
  beforeEach(() => {
    mockFetch.mockReset();
    vi.stubGlobal('fetch', mockFetch);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('rejects instead of returning nothing', async () => {
    mockFetch.mockResolvedValue(new Response(null, { status: 204 }));

    await expect(getRepoCacheUsage()).rejects.toThrow('The server returned no repository cache usage.');
  });
});
