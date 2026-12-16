import { useQuery } from '@tanstack/react-query';
import { useAccessCheckedRead } from '../../../auth/useAccessCheckedRead';
import { fetchTask } from '../../../data/tasks';

/**
 * @description Loads one task for the detail page. A failure is reported on
 * the first attempt: the page names a 404 as "not found" at once rather than
 * holding a spinner through retries. A 401 or 403 signs the user out.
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
  });
};
