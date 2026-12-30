import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useState } from 'react';
import { useAccessCheckedRead } from '../../auth/useAccessCheckedRead';
import { HttpError } from '../../data/httpError';
import { buildQueryString, httpClient } from '../../data/httpClient';
import type { AppSummariesResponse, AppSummary, OverviewWindow, TimeRange } from './types';
import { WINDOW_SECONDS } from './types';

/** How often the page reads the aggregate again while its tab is visible. */
const REFRESH_MS = 60_000;

interface AppSummariesState {
  readonly apps: AppSummary[];
  /** True only while there is nothing to render yet. */
  readonly isPending: boolean;
  /** True while the rows on screen still belong to the previous window. */
  readonly isRefreshing: boolean;
  /**
   * The range the rows on screen were counted over, in unix seconds. Zero
   * until the first answer lands; nothing reads it while `isPending` is true.
   */
  readonly range: TimeRange;
  readonly error: unknown;
  /** Starts over after a failure, as a first load. */
  readonly refetch: () => void;
}

/** One answer from the backend, with the range it was counted over. */
interface AppSummariesAnswer {
  readonly apps: AppSummary[];
  readonly range: TimeRange;
}

const NO_RANGE: TimeRange = { start: 0, end: 0 };

/**
 * @description Reads the per-app aggregate for one window.
 * @param window the overview window
 * @returns the rows and the range they were counted over
 * @throws HttpError when the body reports a soft error, or with status 0 when a 2xx
 * carried no application list
 */
const fetchAppSummaries = async (window: OverviewWindow): Promise<AppSummariesAnswer> => {
  // The range is pinned per fetch rather than per render, so a re-render
  // cannot slide it and make two numbers on screen disagree.
  const end = Math.floor(Date.now() / 1000);
  const range: TimeRange = { start: end - WINDOW_SECONDS[window], end };
  const query = buildQueryString({ from_timestamp: range.start, to_timestamp: range.end });
  const { data, status } = await httpClient<AppSummariesResponse>(`/api/v1/apps/summary${query}`);
  // A soft error in the body means the aggregate failed; surfacing it as an
  // error keeps the page from rendering zeros as if they were counts.
  if (data?.error) {
    throw new HttpError(data.error, status, data);
  }
  // The server always sends the list, so its absence means an intermediary answered.
  if (!data?.apps) {
    throw new HttpError('The server returned no application data', 0);
  }
  return { apps: data.apps, range };
};

/**
 * @description Loads the per-application aggregate for one window. Counts come
 * from the backend, so nothing here is a sample of a page. Rows from the
 * previous window stay until the next answer lands, which is what keeps a
 * window switch from unmounting the page. A visible tab reads again every minute,
 * silently. A 401 or 403 that cannot be recovered from signs the user out.
 * @param window the selected look-back range
 * @returns the summaries, the range they cover, both loading flags, any error,
 * and a refetch callback
 */
export const useAppSummaries = (window: OverviewWindow): AppSummariesState => {
  const checkedRead = useAccessCheckedRead();
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: ['apps-summary', window],
    queryFn: () => checkedRead(() => fetchAppSummaries(window)),
    placeholderData: keepPreviousData,
    retry: false,
    // Polling a window that never answered would flash skeletons over its error, so only
    // Retry or a return to the tab reads it again.
    refetchInterval: ({ state }) => (state.data ? REFRESH_MS : false),
    refetchOnWindowFocus: ({ state }) => Date.now() - state.dataUpdatedAt >= REFRESH_MS,
  });

  const refetch = useCallback(() => {
    void queryClient.resetQueries({ queryKey: ['apps-summary', window] });
  }, [queryClient, window]);

  // A failed window has no data of its own, yet the range must stay that of
  // the rows it replaced. Setting state during render is React's pattern for
  // remembering a value from an earlier render.
  const [lastRange, setLastRange] = useState(NO_RANGE);
  const answeredRange = query.data?.range;
  if (answeredRange && answeredRange !== lastRange) {
    setLastRange(answeredRange);
  }

  // A failure takes the rows with it: they belong to a window or a moment
  // nobody is looking at any more.
  const apps = query.isError ? [] : (query.data?.apps ?? []);

  return {
    apps,
    // The previous window's rows can be none, which says nothing about this one.
    isPending: query.isPending || (query.isPlaceholderData && apps.length === 0),
    isRefreshing: query.isPlaceholderData && apps.length > 0,
    range: answeredRange ?? lastRange,
    error: query.error,
    refetch,
  };
};
