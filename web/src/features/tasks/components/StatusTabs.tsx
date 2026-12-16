import { useMemo } from 'react';
import { Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { useQuery } from '@tanstack/react-query';
import { useAccessCheckedRead } from '../../../auth/useAccessCheckedRead';
import { fetchTasks, type TaskListQueryFilter } from '../../../data/tasks';
import { TASK_LISTS_KEY } from '../useTaskList';
import { tokens } from '../../../theme/tokens';
import { PillTabs, type PillTabSpec } from './PillTabs';

interface StatusTabsProps {
  /** The selected status, or null for All. */
  readonly value: string | null;
  readonly onChange: (next: string | null) => void;
  /** The list's filter; its status is ignored, so every pill counts under the same scope. */
  readonly filter: TaskListQueryFilter;
}

interface TabSpec {
  readonly id: string | null;
  readonly label: string;
  readonly statusFilter?: string;
}

const TABS: ReadonlyArray<TabSpec> = [
  { id: null, label: 'All' },
  { id: 'in progress', label: 'In progress', statusFilter: 'in progress' },
  { id: 'failed', label: 'Failed', statusFilter: 'failed' },
];

// staleTime only dedupes mounts and tab switches: the toolbar's refresh
// invalidates the query, and invalidation refetches regardless of staleTime, so
// this is not a ceiling on how often the wide page below is fetched.
const STATUS_QUERY_OPTS = {
  staleTime: 30_000,
  retry: false,
  refetchOnWindowFocus: false,
} as const;

/** Page size of the count query — the ceiling on client-side status grouping. */
const TASK_COUNT_PAGE_SIZE = 1000;

interface StatusCountSnapshot {
  /** Task count for the parent filters with the status filter ignored. */
  readonly total: number;
  readonly counts: Map<string, number>;
  /** True when the counts are lower bounds because the page cut the result set. */
  readonly truncated: boolean;
  /** True until the first snapshot lands, so pills can avoid claiming zero. */
  readonly unavailable: boolean;
}

/**
 * Strips the status entry from the list filter so all counts reflect
 * every status (instead of only the currently selected pill) while still
 * respecting the user's app/time-range filters.
 */
const dropStatusFilter = (filter: TaskListQueryFilter): TaskListQueryFilter => {
  if (!('status' in filter)) return filter;
  const next = { ...filter };
  delete next.status;
  return next;
};

/**
 * Counts tasks per status from a single query under the list's filter minus
 * `status`, so one query feeds every pill. A 401 or 403 signs the user out.
 *
 * `total` is the backend's own count and stays exact whatever the page size.
 * The per-status counts are grouped from the fetched rows, so a result set wider
 * than `TASK_COUNT_PAGE_SIZE` makes them lower bounds and sets `truncated`.
 */
const useTaskStatusCounts = (listFilter: TaskListQueryFilter): StatusCountSnapshot => {
  const checkedRead = useAccessCheckedRead();
  const filter = useMemo(() => dropStatusFilter(listFilter), [listFilter]);
  const query = { filter, page: 1, perPage: TASK_COUNT_PAGE_SIZE };
  const { data: result } = useQuery({
    queryKey: [...TASK_LISTS_KEY, query],
    queryFn: () => checkedRead(() => fetchTasks(query)),
    ...STATUS_QUERY_OPTS,
  });
  const data = result?.data;
  const total = result?.total;

  return useMemo(() => {
    const counts = new Map<string, number>();
    (data ?? []).forEach(task => {
      if (!task.status) return;
      counts.set(task.status, (counts.get(task.status) ?? 0) + 1);
    });
    const resolvedTotal = typeof total === 'number' ? total : 0;
    const loaded = Array.isArray(data);
    const truncated = loaded && data.length < resolvedTotal;
    return { total: resolvedTotal, counts, truncated, unavailable: !loaded };
  }, [data, total]);
};

// A pending or failed count query must not render as "0" — that reads as "no
// such tasks" next to a populated grid. `retry` is off, so a failed first fetch
// keeps the placeholder until the next refresh; once a snapshot has landed,
// react-query keeps it and later failures leave the last known counts on screen.
const COUNT_UNAVAILABLE = '—';

const formatCount = (n: number, truncated: boolean) => (truncated ? `${n}+` : String(n));

/**
 * Pill-tab row for filtering the recent list by status. Every count — "All"
 * included — comes from one cached query that ignores the status filter, so
 * selecting a pill never rewrites the other pills' numbers. The list's own
 * total is deliberately not used for "All": it honours the active status
 * filter and would read 0 on a tab whose status has no tasks.
 */
export const StatusTabs = ({ value, onChange, filter }: StatusTabsProps) => {
  const theme = useTheme();
  const { total, counts: statusCounts, truncated, unavailable } = useTaskStatusCounts(filter);

  const counts: Record<string, number> = {
    all: total,
    'in progress': statusCounts.get('in progress') ?? 0,
    failed: statusCounts.get('failed') ?? 0,
  };

  const isDark = theme.palette.mode === 'dark';
  const pillTabs: PillTabSpec[] = TABS.map(tab => {
    const isActive = (value ?? null) === (tab.id ?? null);
    // The "All" pill is the query's own total, which is exact regardless of
    // perPage; only the status-grouped pills are counted from the fetched rows
    // and thus subject to truncation, so only they get the "+".
    const showTruncation = tab.id !== null && truncated;
    const activeCountBg = isDark ? tokens.accentSoftDark : tokens.accentSoft;
    const idleCountBg = isDark ? 'rgba(255, 255, 255, 0.08)' : 'rgba(0, 0, 0, 0.04)';

    return {
      id: tab.id,
      label: tab.label,
      badge: (
        <Typography
          component="span"
          // The placeholder glyph is announced as "em dash" at best, so give
          // screen readers the reason for the missing number instead.
          aria-label={unavailable ? 'count unavailable' : undefined}
          sx={{
            fontFamily: tokens.fontMono,
            fontSize: 11,
            lineHeight: 1,
            padding: '1px 6px',
            borderRadius: tokens.radiusPill,
            backgroundColor: isActive ? activeCountBg : idleCountBg,
            color: isActive ? tokens.accent : 'inherit',
          }}
        >
          {unavailable ? COUNT_UNAVAILABLE : formatCount(counts[tab.id ?? 'all'] ?? 0, showTruncation)}
        </Typography>
      ),
    };
  });

  return <PillTabs tabs={pillTabs} value={value} onChange={onChange} ariaLabel="Status filter" />;
};
