import type { HistorySearch } from '../../routing/search';
import type { TimeRange } from './types';

/**
 * @description Builds the search params of a `/history` link for one app over a
 * range. History, not Recent Tasks: Recent only reaches back 24 h, so a longer
 * window would open on an empty list.
 * @param app the application name
 * @param range the range, in unix seconds, the overview counted over
 * @returns the params filtering History to the app and range
 */
export const historySearch = (app: string, range: TimeRange): HistorySearch => ({
  app,
  startDate: range.start,
  endDate: range.end,
});
