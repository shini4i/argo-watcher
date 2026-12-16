import { normalizeApplicationFilterValue } from '../features/tasks/components/ApplicationFilter';

/** Query parameters of the Recent list, `/tasks`. A missing key is a filter nobody set. */
export interface RecentSearch {
  app?: string;
  status?: string;
  search?: string;
  /** `everyone` only ever comes from a link: the app leaves the default out of the URL. */
  scope?: 'mine' | 'everyone';
}

/** Query parameters of the History list, `/history`. Dates are unix seconds. */
export interface HistorySearch {
  app?: string;
  startDate?: number;
  endDate?: number;
}

/** Query parameters of the Overview, `/overview`. */
export interface OverviewSearch {
  /** Comma-separated applications to pin; present but empty clears the pins. */
  pinned?: string;
}

/**
 * @description Reads a query string into raw strings. The router's default
 * parser decodes values as JSON, which would turn an application named `123` or
 * `true` into a number or a boolean. A repeated parameter keeps its first value.
 * @param query the query string, with or without its leading `?`
 * @returns one string per parameter
 */
export const parseSearch = (query: string): Record<string, string> => {
  const params = new URLSearchParams(query);
  return Object.fromEntries([...params.keys()].map(key => [key, params.get(key) ?? '']));
};

/**
 * @description Writes search params as a plain query string, dropping undefined ones.
 * @param search the params to write
 * @returns the query string with its leading `?`, or '' when nothing is set
 */
export const stringifySearch = (search: Record<string, unknown>): string => {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search)) {
    if (value !== undefined && value !== null) {
      params.set(key, String(value as string | number));
    }
  }
  const query = params.toString();
  return query ? `?${query}` : '';
};

const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim() ? value : undefined;

const application = (value: unknown): string | undefined =>
  (typeof value === 'string' && normalizeApplicationFilterValue(value)) || undefined;

const timestamp = (value: unknown): number | undefined => {
  if (value === undefined || value === '') {
    return undefined;
  }
  const seconds = Number(value);
  return Number.isFinite(seconds) ? seconds : undefined;
};

// Every key is always returned: the router merges the result over the raw params,
// so a rejected value has to be overwritten with undefined, not left out.

/** Validates the Recent list's query parameters, dropping what it cannot use. */
export const validateRecentSearch = (raw: Record<string, unknown>): RecentSearch => ({
  app: application(raw.app),
  status: text(raw.status),
  search: text(raw.search)?.trim(),
  scope: raw.scope === 'mine' || raw.scope === 'everyone' ? raw.scope : undefined,
});

/** Validates the History list's query parameters, dropping what it cannot use. */
export const validateHistorySearch = (raw: Record<string, unknown>): HistorySearch => ({
  app: application(raw.app),
  startDate: timestamp(raw.startDate),
  endDate: timestamp(raw.endDate),
});

/** Validates the Overview's query parameters. */
export const validateOverviewSearch = (raw: Record<string, unknown>): OverviewSearch => ({
  pinned: typeof raw.pinned === 'string' ? raw.pinned : undefined,
});
