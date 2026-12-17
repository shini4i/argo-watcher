import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useCallback, useState } from 'react';
import { HttpError } from '../../data/httpError';
import { buildQueryString, httpClient } from '../../data/httpClient';
import type { AppSummariesResponse, AppSummary, OverviewWindow, TimeRange } from './types';
import { WINDOW_SECONDS } from './types';

interface AppSummariesState {
  readonly apps: AppSummary[];
  /** True only while there is nothing to render yet. */
  readonly isPending: boolean;
  /** True while a fetch runs over rows already on screen. */
  readonly isRefreshing: boolean;
  /**
   * The range the rows on screen were counted over, in unix seconds. Zero
   * until the first answer lands; nothing reads it while `isPending` is true.
   */
  readonly range: TimeRange;
  readonly error: unknown;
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
 * @throws HttpError when the body reports a soft error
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
  return { apps: data?.apps ?? [], range };
};

/**
 * @description Loads the per-application aggregate for one window. Counts come
 * from the backend, so nothing here is a sample of a page. Rows from the
 * previous window stay until the next answer lands, which is what keeps a
 * window switch from unmounting the page.
 * @param window the selected look-back range
 * @returns the summaries, the range they cover, both loading flags, any error,
 * and a refetch callback
 */
export const useAppSummaries = (window: OverviewWindow): AppSummariesState => {
  const query = useQuery({
    queryKey: ['apps-summary', window],
    queryFn: () => fetchAppSummaries(window),
    placeholderData: keepPreviousData,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const { refetch: refetchQuery } = query;

  const refetch = useCallback(() => {
    void refetchQuery();
  }, [refetchQuery]);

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

  // Both flags key on what is on screen rather than on how many fetches have
  // run: a retry after a failure has nothing to show and owes the reader a
  // skeleton, exactly as the first load does.
  return {
    apps,
    isPending: query.isFetching && apps.length === 0,
    isRefreshing: query.isFetching && apps.length > 0,
    range: answeredRange ?? lastRange,
    // Retry replaces the failure, so the error screen goes with the click.
    error: query.isError && !query.isFetching ? query.error : null,
    refetch,
  };
};
