/** Statuses of a task whose deployment did not land. Mirrors failedTaskStatuses in constants.go. */
export const FAILED_STATUSES: ReadonlySet<string> = new Set([
  'failed',
  'aborted',
  'argocd is unavailable',
  'cannot connect to database',
  'failed to login to argocd',
]);
