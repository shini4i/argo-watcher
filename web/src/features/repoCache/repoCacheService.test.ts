import { beforeEach, describe, expect, it, vi } from 'vitest';
import { httpClient } from '../../data/httpClient';
import { purgeRepoCache } from './repoCacheService';

vi.mock('../../data/httpClient', () => ({
  httpClient: vi.fn(),
}));

describe('purgeRepoCache', () => {
  beforeEach(() => {
    vi.mocked(httpClient).mockReset();
  });

  it('sends DELETE and returns the number of removed repositories', async () => {
    vi.mocked(httpClient).mockResolvedValue({ data: { removed: 3 }, status: 200, headers: new Headers() });

    await expect(purgeRepoCache()).resolves.toBe(3);
    expect(httpClient).toHaveBeenCalledWith('/api/v1/repo-cache', { method: 'DELETE' });
  });

  it('passes the server refusal through', async () => {
    vi.mocked(httpClient).mockRejectedValue(new Error('deployments are in progress'));

    await expect(purgeRepoCache()).rejects.toThrow('deployments are in progress');
  });
});
