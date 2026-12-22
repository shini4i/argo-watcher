import { useQuery } from '@tanstack/react-query';
import { useAccessCheckedRead } from '../../../auth/useAccessCheckedRead';
import { fetchTask } from '../../../data/tasks';
import { isRunningStatus } from '../utils/statusPresentation';

/**
 * @description Loads one task for the detail page. A failure is reported on
 * the first attempt: the page names a 404 as "not found" at once rather than
 * holding a spinner through retries. A 401 or 403 that cannot
 * be recovered from signs the user out. While the
 * task is in progress it is re-read every 10 seconds, also in a background tab.
 * @param id the task id, or nothing to skip the query
 * @returns the query result: `data`, `isLoading`, `isError`, `error` and `refetch`
 */
export const useTask = (id: string | undefined) => {
  const checkedRead = useAccessCheckedRead();
  return useQuery({
    queryKey: ['task', id],
    queryFn: () => checkedRead(() => fetchTask(id ?? '')),
    enabled: Boolean(id),
    retry: false,
    refetchInterval: query => (isRunningStatus(query.state.data?.status) ? 10_000 : false),
    refetchIntervalInBackground: true,
  });
};
