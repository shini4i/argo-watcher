import { useCallback, useEffect, useState } from 'react';
import { HttpError } from 'react-admin';
import { buildQueryString, httpClient } from '../../data/httpClient';
import type { AppSummariesResponse, AppSummary, OverviewWindow, TimeRange } from './types';
import { WINDOW_SECONDS } from './types';

interface AppSummariesState {
  readonly apps: AppSummary[];
  /** True only before the first answer: there is nothing to render yet. */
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

/** The outcome of the most recent fetch that finished, keyed by its request. */
interface SettledFetch {
  readonly key: number;
  readonly apps: AppSummary[];
  readonly range: TimeRange;
  readonly error: unknown;
}

const NO_RANGE: TimeRange = { start: 0, end: 0 };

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
  const [settled, setSettled] = useState<SettledFetch | null>(null);
  const [requestKey, setRequestKey] = useState(0);
  const [requestedWindow, setRequestedWindow] = useState(window);

  const refetch = useCallback(() => setRequestKey(key => key + 1), []);

  // Every fetch gets its own key: two refetches inside the same second still
  // run twice, and returning to a window cannot match the answer it got
  // before the detour. Adjusting state during render is React's pattern for
  // reacting to a prop change without an extra effect pass.
  if (requestedWindow !== window) {
    setRequestedWindow(window);
    setRequestKey(key => key + 1);
  }

  useEffect(() => {
    let cancelled = false;
    // The range is pinned per fetch rather than per render, so a re-render
    // cannot slide it and make two numbers on screen disagree.
    const end = Math.floor(Date.now() / 1000);
    const requestedRange: TimeRange = { start: end - WINDOW_SECONDS[window], end };

    // A failure clears the rows but keeps the range of the rows it replaced.
    const settleWithError = (error: unknown) =>
      setSettled(previous => ({
        key: requestKey,
        apps: [],
        range: previous?.range ?? requestedRange,
        error,
      }));

    const query = buildQueryString({
      from_timestamp: requestedRange.start,
      to_timestamp: requestedRange.end,
    });
    httpClient<AppSummariesResponse>(`/api/v1/apps/summary${query}`)
      .then(({ data, status }) => {
        if (cancelled) {
          return;
        }
        // A soft error in the body means the aggregate failed; surfacing it as
        // an error keeps the page from rendering zeros as if they were counts.
        // Stale rows go with it: they belong to a window nobody asked for.
        if (data?.error) {
          settleWithError(new HttpError(data.error, status, data));
          return;
        }
        setSettled({ key: requestKey, apps: data?.apps ?? [], range: requestedRange, error: null });
      })
      .catch(cause => {
        if (!cancelled) {
          settleWithError(cause);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [window, requestKey]);

  const apps = settled?.apps ?? [];
  const isFetching = settled?.key !== requestKey;

  // Both flags key on what is currently on screen rather than on how many
  // fetches have run: a retry after a failure has nothing to show and owes the
  // reader a skeleton, exactly as the first load does.
  return {
    apps,
    isPending: isFetching && apps.length === 0,
    isRefreshing: isFetching && apps.length > 0,
    range: settled?.range ?? NO_RANGE,
    // Retry replaces the failure, so the error screen goes with the click.
    error: isFetching ? null : settled.error,
    refetch,
  };
};
