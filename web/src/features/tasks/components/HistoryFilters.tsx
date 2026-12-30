import { useCallback, useMemo, useState } from 'react';
import { Stack } from '@mui/material';
import { useNavigate, useSearch } from '@tanstack/react-router';
import type { TaskListQueryFilter } from '../../../data/tasks';
import type { Task } from '../../../data/types';
import { validateHistorySearch, type HistorySearch } from '../../../routing/search';
import { safeGetItem, safeRemoveItem, safeSetItem } from '../../../shared/utils';
import { ActiveFilterBar, type FilterChipDescriptor } from './ActiveFilterBar';
import { ApplicationFilter } from './ApplicationFilter';
import { DateRangePicker } from './dateRange/DateRangePicker';
import { ListToolbar } from './ListToolbar';
import { useTimezone } from '../../../shared/providers/TimezoneProvider';

interface HistoryFiltersValues {
  app: string;
  start: number | null;
  end: number | null;
}

const DEFAULTS: HistoryFiltersValues = { app: '', start: null, end: null };

const STORAGE_KEY = 'historyTasks';

/** Reads the filters a past visit picked, through the same validation as a link's. */
const readStored = (): HistorySearch =>
  validateHistorySearch({
    app: safeGetItem(`${STORAGE_KEY}.app`) ?? undefined,
    startDate: safeGetItem(`${STORAGE_KEY}.start`) ?? undefined,
    endDate: safeGetItem(`${STORAGE_KEY}.end`) ?? undefined,
  });

const writeField = (field: string, value: string | number | undefined): void => {
  const key = `${STORAGE_KEY}.${field}`;
  if (value === undefined) {
    safeRemoveItem(key);
  } else {
    safeSetItem(key, String(value));
  }
};

/** Stores the filters `search` names, leaving the others as remembered. */
const writeStored = (search: HistorySearch): void => {
  if ('app' in search) writeField('app', search.app);
  if ('startDate' in search) writeField('start', search.startDate);
  if ('endDate' in search) writeField('end', search.endDate);
};

/** Names the given filters as the URL does; an empty one is present but undefined. */
const toSearch = (values: Partial<HistoryFiltersValues>): HistorySearch => ({
  ...('app' in values && { app: values.app || undefined }),
  ...('start' in values && { startDate: values.start ?? undefined }),
  ...('end' in values && { endDate: values.end ?? undefined }),
});

const TRIGGER_FORMAT: Intl.DateTimeFormatOptions = { day: '2-digit', month: 'short', year: 'numeric' };

export interface HistoryTaskFilters {
  /** What the list is filtered by now. */
  readonly applied: HistoryFiltersValues;
  /** `applied` as the task query takes it. */
  readonly filter: TaskListQueryFilter;
  /** Changes the named filters, and remembers those alone: the others may be a link's. */
  readonly apply: (patch: Partial<HistoryFiltersValues>) => void;
  /** Clears the application and the date range. */
  readonly clearAll: () => void;
}

/**
 * @description Owns the History list's filters, so the page reads under them
 * and the toolbar edits them. Each one comes from the URL, or from the last
 * picked value when the URL does not name it.
 * @returns the filters, the filter to read under, and the functions changing them
 */
export const useHistoryTaskFilters = (): HistoryTaskFilters => {
  const search = useSearch({ from: '/history' });
  const navigate = useNavigate({ from: '/history' });
  const [stored, setStored] = useState(readStored);

  const app = search.app ?? stored.app ?? '';
  const start = search.startDate ?? stored.startDate ?? null;
  const end = search.endDate ?? stored.endDate ?? null;
  const applied = useMemo(() => ({ app, start, end }), [app, start, end]);
  const filter = useMemo(
    () => ({
      ...(app && { app }),
      ...(start !== null && { start }),
      ...(end !== null && { end }),
    }),
    [app, start, end],
  );

  const apply = useCallback(
    (patch: Partial<HistoryFiltersValues>) => {
      const picked = toSearch(patch);
      const shown = toSearch({ ...applied, ...patch });
      setStored(previous => ({ ...previous, ...picked }));
      writeStored(picked);
      void navigate({
        to: '.',
        search: previous => ({ ...previous, ...shown }),
        replace: true,
        resetScroll: false,
      });
    },
    [applied, navigate],
  );
  const clearAll = useCallback(() => apply(DEFAULTS), [apply]);

  return { applied, filter, apply, clearAll };
};

interface HistoryFiltersProps {
  readonly filters: HistoryTaskFilters;
  /** Rows on screen; the application picker offers their names. */
  readonly records: readonly Task[] | undefined;
}

/**
 * @description Filter bar for the history list: date range, application picker
 * and the active-filter chips.
 */
export const HistoryFilters = ({ filters, records }: HistoryFiltersProps) => {
  const { formatDate } = useTimezone();
  const rows = useMemo(() => records ?? [], [records]);
  const { applied, apply, clearAll } = filters;

  const handleAppChange = useCallback(
    (next: string) => {
      apply({ app: next });
    },
    [apply],
  );

  const handleRangeApply = useCallback(
    (range: { start: number | null; end: number | null }) => {
      apply({ start: range.start, end: range.end });
    },
    [apply],
  );

  const chips: FilterChipDescriptor[] = [];
  if (applied.app) {
    chips.push({
      key: 'app',
      labelPrefix: 'app',
      labelValue: applied.app,
      onRemove: () => apply({ app: '' }),
    });
  }
  if (applied.start !== null && applied.end !== null) {
    chips.push({
      key: 'range',
      labelPrefix: 'range',
      labelValue: `${formatDate(applied.start, TRIGGER_FORMAT)} → ${formatDate(applied.end, TRIGGER_FORMAT)}`,
      onRemove: () => apply({ start: null, end: null }),
    });
  }

  return (
    <Stack spacing={0.5} sx={{ width: '100%' }}>
      <ListToolbar
        left={
          <DateRangePicker
            value={{ start: applied.start, end: applied.end }}
            onApply={handleRangeApply}
          />
        }
        right={
          <ApplicationFilter
            storageKey={`${STORAGE_KEY}.app`}
            records={rows}
            value={applied.app}
            onChange={handleAppChange}
          />
        }
      />
      <ActiveFilterBar chips={chips} onClearAll={chips.length > 0 ? clearAll : undefined} />
    </Stack>
  );
};
