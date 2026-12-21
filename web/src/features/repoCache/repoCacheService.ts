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

/** Size of the volume holding the repository cache on one replica, in bytes. */
export interface RepoCacheUsage {
  total_bytes: number;
  used_bytes: number;
  /** What argo-watcher can still write: excludes the blocks reserved for root. */
  available_bytes: number;
  /** Number of cached repository clones. */
  repos: number;
}

/**
 * Reads the repository cache usage of the replica that serves the request.
 * @throws When the server cannot read the volume or answers without a body.
 * @returns The volume size and the number of cached repositories.
 */
export const getRepoCacheUsage = async (): Promise<RepoCacheUsage> => {
  const response = await httpClient<RepoCacheUsage>('/api/v1/repo-cache');
  if (!response.data) {
    throw new Error('The server returned no repository cache usage.');
  }
  return response.data;
};
