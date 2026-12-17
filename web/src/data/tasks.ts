import { HttpError } from './httpError';
import { buildQueryString, httpClient } from './httpClient';
import type { TaskListFilter, TaskListResult, TasksResponse, TaskStatus } from './types';

const TASKS_ENDPOINT = '/api/v1/tasks';

// Mirrors the backend's allowedTaskStatusFilters (internal/models/constants.go).
// Stale URL or localStorage values that don't match are dropped before we hit
// the wire so they don't trigger a 400 from the validating handler.
const ALLOWED_TASK_STATUSES: ReadonlySet<string> = new Set([
  'app not found',
  'in progress',
  'failed',
  'aborted',
  'argocd is unavailable',
  'cannot connect to database',
  'failed to login to argocd',
  'deployed',
  'accepted',
  'cancelled',
]);

/** Filter keys the list views send, plus the `start`/`end` aliases they map to `from`/`to`. */
export type TaskListQueryFilter = TaskListFilter & { start?: number; end?: number };

/** One page of the task list. `page` counts from 1. */
export interface TaskListQuery {
  readonly filter?: TaskListQueryFilter;
  readonly page: number;
  readonly perPage: number;
}

const toUnixSeconds = (value: Date | string | number | undefined, fallback: number): number => {
  if (value === undefined || value === null) {
    return fallback;
  }

  if (value instanceof Date) {
    return Math.floor(value.getTime() / 1000);
  }

  const parsed = typeof value === 'string' ? Date.parse(value) : Number(value) * 1000;
  if (Number.isNaN(parsed)) {
    return fallback;
  }

  return Math.floor(parsed / 1000);
};

const selectListWindow = (filter: TaskListQueryFilter) => {
  const nowSeconds = Math.floor(Date.now() / 1000);
  const defaultFrom = nowSeconds - 24 * 60 * 60;

  const fromCandidate = filter.start ?? filter.from;
  const toCandidate = filter.end ?? filter.to;

  return {
    from: fromCandidate == null ? defaultFrom : toUnixSeconds(fromCandidate, defaultFrom),
    to: toCandidate == null ? undefined : toUnixSeconds(toCandidate, nowSeconds),
    app: filter.app,
    status: filter.status && ALLOWED_TASK_STATUSES.has(filter.status) ? filter.status : undefined,
    search: filter.search?.trim() || undefined,
    author: filter.author?.trim() || undefined,
  };
};

/**
 * @description Reads one page of tasks. Without a `from` the window starts
 * 24 hours ago; a status the backend does not accept is dropped.
 * @param query the filter and the page to read
 * @returns the page's rows and the total across all pages
 * @throws HttpError on a failed request, or with status 0 when a 2xx carried no JSON
 */
export const fetchTasks = async ({ filter = {}, page, perPage }: TaskListQuery): Promise<TaskListResult> => {
  const timeframe = selectListWindow(filter);

  const query = buildQueryString({
    from_timestamp: timeframe.from,
    to_timestamp: timeframe.to,
    app: timeframe.app,
    status: timeframe.status,
    search: timeframe.search,
    author: timeframe.author,
    limit: perPage,
    offset: (page - 1) * perPage,
  });

  const { data: response } = await httpClient<TasksResponse>(`${TASKS_ENDPOINT}${query}`);
  // httpClient throws on a real error status, so an empty body here is a 2xx that
  // carried no JSON — an intermediary answering, not an estate with no tasks.
  // Status 0 says transport, matching fetchTask.
  if (!response) {
    throw new HttpError('The server returned no task data', 0);
  }

  // Backend returns HTTP 200 with a non-empty `error` field when ArgoCD is unreachable.
  // Not rejecting lets the empty-state placeholder render instead of leaving the
  // list in its loading skeleton forever.
  if (response.error) {
    console.warn(`Tasks endpoint reported a soft error: ${String(response.error).slice(0, 200)}`);
  }

  // Go's `omitempty` drops `total` on an empty result set, hence the coalesce to 0.
  return {
    data: response.tasks ?? [],
    total: response.total ?? 0,
  };
};

/**
 * @description Reads one task by id.
 * @param id the task id
 * @returns the task
 * @throws HttpError with the response status on a failed request or a body
 * reporting an error, or with status 0 when a 2xx carried no JSON
 */
export const fetchTask = async (id: string): Promise<TaskStatus> => {
  const { data, status } = await httpClient<TaskStatus>(`${TASKS_ENDPOINT}/${encodeURIComponent(id)}`);
  // httpClient throws on a real 404, so an empty body here is a 2xx that carried no
  // JSON — an intermediary answering, not a missing task. Status 0 says transport.
  if (!data) {
    throw new HttpError('The server returned no task data', 0);
  }
  // The real response status, never a synthesized 404: this body reports an error on a
  // success, and describeReadFailure names it as such rather than as a missing task.
  if (data.error) {
    throw new HttpError(data.error, status, data);
  }

  return data;
};
