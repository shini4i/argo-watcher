import { buildQueryString, httpClient } from '../../data/httpClient';

/** Size of the volume holding the repository cache on one replica, in bytes. */
export interface RepoCacheUsage {
  total_bytes: number;
  used_bytes: number;
  /** What argo-watcher can still write: excludes the blocks reserved for root. */
  available_bytes: number;
  /** Number of cached repository clones. */
  repos: number;
}

/** One running server instance and its repository cache. */
export interface RepoCacheReplica {
  name: string;
  /** Null when the replica could not read its cache volume. */
  usage: RepoCacheUsage | null;
  /** True from the purge request until the replica has carried it out. */
  purge_pending: boolean;
  /** Null while the replica has not finished a purge. */
  last_purge: { finished_at: string; removed: number; failed: boolean } | null;
}

/**
 * Asks running replicas to delete their GitOps repository cache. Each one does so within
 * seconds; `purge_pending` in the replica list tells when it is done.
 * @param replica The replica to purge; every running one when omitted.
 * @throws The server's reason when it refuses, such as a deployment in progress.
 */
export const purgeRepoCache = async (replica?: string): Promise<void> => {
  await httpClient(`/api/v1/repo-cache${buildQueryString({ replica })}`, { method: 'DELETE' });
};

/**
 * Lists the running replicas with their repository cache.
 * @throws When the server cannot list them or answers without a body.
 */
export const listRepoCaches = async (): Promise<RepoCacheReplica[]> => {
  const response = await httpClient<{ replicas: RepoCacheReplica[] }>('/api/v1/repo-cache');
  if (!response.data) {
    throw new Error('The server returned no repository cache usage.');
  }
  return response.data.replicas;
};
