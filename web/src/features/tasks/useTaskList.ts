import { useCallback, useState } from 'react';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAccessCheckedRead } from '../../auth/useAccessCheckedRead';
import { fetchTasks, type TaskListQueryFilter } from '../../data/tasks';
import type { Task } from '../../data/types';
import { useNotify } from '../../shared/providers/NotificationProvider';
import {
  readPersistentPerPage,
  writePersistentPerPage,
} from '../../shared/hooks/usePersistentPerPage';
import { normalizeError } from '../../shared/utils';

/** Prefix of every task-list query key: the table's and the status counts' alike. */
export const TASK_LISTS_KEY = ['tasks'] as const;

/** The page a list was on, and the filter it was on it under. */
interface RememberedPage {
  readonly page: number;
  readonly filter: string;
}

/**
 * Pages per list, kept in memory: the URL carries no page, so Back from a task
 * restores it from here. A reload starts over on page 1.
 */
const rememberedPages = new Map<string, RememberedPage>();

/** Inputs to useTaskList. */
export interface TaskListOptions {
  /** Names the list whose page is remembered, e.g. `recentTasks`. */
  readonly stateKey: string;
  /** localStorage key of the page size. */
  readonly perPageStorageKey: string;
  readonly defaultPerPage: number;
  /** The filter to read under; a change returns the list to page 1. */
  readonly filter: TaskListQueryFilter;
}

/** One page of a task list, plus the controls that move between pages. */
export interface TaskListResult {
  /** Rows of the current page; the previous page's while the next one loads. */
  readonly data: Task[] | undefined;
  readonly total: number | undefined;
  /** True only until the first page lands. */
  readonly isPending: boolean;
  readonly error: unknown;
  readonly page: number;
  readonly perPage: number;
  readonly setPage: (page: number) => void;
  /** Stores the size and returns to page 1. */
  readonly setPerPage: (perPage: number) => void;
}

/**
 * @description Refetches every task list on screen, status counts included.
 * @returns a stable callback
 */
export const useRefreshTaskLists = (): (() => void) => {
  const queryClient = useQueryClient();
  return useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: TASK_LISTS_KEY });
  }, [queryClient]);
};

/**
 * @description Reads one page of tasks for the Recent or History list. A
 * failed read is reported at once, as a notification too, and a 401 or 403
 * that cannot be recovered from signs the user out.
 * @param options the list's name, page-size storage and filter
 * @returns the page's rows and the controls that move between pages
 */
export const useTaskList = ({
  stateKey,
  perPageStorageKey,
  defaultPerPage,
  filter,
}: TaskListOptions): TaskListResult => {
  const checkedRead = useAccessCheckedRead();
  const notify = useNotify();
  // Filters are built field by field in a fixed order, so equal filters serialise equally.
  const filterSignature = JSON.stringify(filter);

  const [perPage, setPerPage] = useState(() =>
    readPersistentPerPage(perPageStorageKey, defaultPerPage),
  );
  const [remembered, setRemembered] = useState<RememberedPage>(
    () => rememberedPages.get(stateKey) ?? { page: 1, filter: filterSignature },
  );
  // A new filter starts on page 1 and forgets the old page, so switching back does not restore it.
  // Adjusted during render, React's documented alternative to a reset effect.
  if (remembered.filter !== filterSignature) {
    const entry = { page: 1, filter: filterSignature };
    rememberedPages.set(stateKey, entry);
    setRemembered(entry);
  }
  const page = remembered.filter === filterSignature ? remembered.page : 1;

  const setPage = useCallback(
    (next: number) => {
      const entry = { page: next, filter: filterSignature };
      rememberedPages.set(stateKey, entry);
      setRemembered(entry);
    },
    [filterSignature, stateKey],
  );

  const changePerPage = useCallback(
    (next: number) => {
      writePersistentPerPage(perPageStorageKey, next);
      setPerPage(next);
      setPage(1);
    },
    [perPageStorageKey, setPage],
  );

  const query = useQuery({
    queryKey: [...TASK_LISTS_KEY, { filter, page, perPage }],
    queryFn: async () => {
      try {
        return await checkedRead(() => fetchTasks({ filter, page, perPage }));
      } catch (error) {
        // A refused read has already ended the session with a toast of its own.
        const { message, status } = normalizeError(error);
        if (status !== 401 && status !== 403) {
          notify(message, { type: 'error' });
        }
        throw error;
      }
    },
    placeholderData: keepPreviousData,
    retry: false,
  });

  const total = query.data?.total;
  // A page past the end (the list shrank under the reader) starts over on
  // page 1. Adjusted during render, React's documented alternative to a reset effect.
  const settled = query.isSuccess && !query.isPlaceholderData;
  if (settled && page > 1 && query.data.data.length === 0) {
    setPage(1);
  }

  return {
    data: query.data?.data,
    total,
    isPending: query.isPending,
    error: query.error,
    page,
    perPage,
    setPage,
    setPerPage: changePerPage,
  };
};

export const __testing = { rememberedPages };
