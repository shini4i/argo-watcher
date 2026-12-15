import { httpClient } from '../../data/httpClient';

/**
 * Deletes the GitOps repository cache on the replica that serves the request.
 * @throws The server's reason when it refuses, such as a deployment in progress.
 * @returns The number of cached repositories removed.
 */
export const purgeRepoCache = async (): Promise<number> => {
  const response = await httpClient<{ removed?: number }>('/api/v1/repo-cache', { method: 'DELETE' });
  return response.data?.removed ?? 0;
};
