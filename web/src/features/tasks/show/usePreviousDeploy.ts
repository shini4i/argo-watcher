import { useQuery } from '@tanstack/react-query';
import { useAccessCheckedRead } from '../../../auth/useAccessCheckedRead';
import { fetchTasks } from '../../../data/tasks';
import type { Task } from '../../../data/types';

// The window ends at this task, so the first rows back are already the older
// ones. Five is only headroom for a burst of same-second deploys sorting ahead
// of the predecessor — the list orders by `created` alone.
const LOOKBACK_ROWS = 5;

// GetTasks counts before it pages, and `tasks` carries no index on `app`, so an
// unbounded `from` makes every detail-page open scan the whole table. Bounding
// it lets the `created` index do the work; a previous deploy older than this is
// reported as none found.
const LOOKBACK_SECONDS = 90 * 24 * 60 * 60;

/**
 * @description Finds the most recent earlier task for the same app, so the
 * detail page can link to what was deployed before this one.
 * @param app the application name, or nothing to skip the query
 * @param taskId the task being viewed, excluded from the result
 * @param created its creation timestamp in seconds; only older tasks qualify
 * @returns the previous task, or null when there is none
 */
export const usePreviousDeploy = (
  app: string | null | undefined,
  taskId: string | undefined,
  created: number | null,
): Task | null => {
  const checkedRead = useAccessCheckedRead();
  const { data } = useQuery({
    queryKey: ['tasks', 'previous-deploy', app, created],
    // Reaches past the list's 24h default, which a previous deploy usually
    // predates, and stops at this task so newer deploys cannot fill the page.
    queryFn: () =>
      checkedRead(() =>
        fetchTasks({
          page: 1,
          perPage: LOOKBACK_ROWS,
          filter: { app: app ?? undefined, from: (created ?? 0) - LOOKBACK_SECONDS, to: created ?? 0 },
        }),
      ),
    enabled: Boolean(app) && created !== null,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: 60_000,
  });

  if (!data || created === null) {
    return null;
  }

  return data.data.find(task => task.id !== taskId && task.created < created) ?? null;
};
