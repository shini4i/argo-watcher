import { useCallback, useMemo } from 'react';
import { Stack } from '@mui/material';
import type { Task } from '../../../data/types';
import {
  useFilterState,
  type FilterStateController,
  type FilterStateSchema,
} from '../../../shared/hooks/useFilterState';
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

const parseNumeric = (raw: string | null): number | null => {
  if (!raw) return null;
  const parsed = Number(raw);
  return Number.isFinite(parsed) ? parsed : null;
};

const SCHEMA: FilterStateSchema<HistoryFiltersValues> = {
  app: {
    fromUrl: raw => raw ?? '',
    toUrl: value => value || null,
    storage: true,
  },
  start: {
    fromUrl: parseNumeric,
    toUrl: value => (value === null ? null : String(value)),
    urlKey: 'startDate',
    storage: true,
  },
  end: {
    fromUrl: parseNumeric,
    toUrl: value => (value === null ? null : String(value)),
    urlKey: 'endDate',
    storage: true,
  },
};

const STORAGE_KEY = 'historyTasks';

const TRIGGER_FORMAT: Intl.DateTimeFormatOptions = { day: '2-digit', month: 'short', year: 'numeric' };

export interface HistoryTaskFilters extends FilterStateController<HistoryFiltersValues> {
  /** Clears the application and the date range. */
  readonly clearAll: () => void;
}

/**
 * @description Owns the History list's filters, so the page reads under them
 * and the toolbar edits them. The application and range are remembered.
 * @returns the filter state, the filter to read under, and `clearAll`
 */
export const useHistoryTaskFilters = (): HistoryTaskFilters => {
  const state = useFilterState({ storageKey: STORAGE_KEY, schema: SCHEMA, defaults: DEFAULTS });
  const { apply } = state;
  const clearAll = useCallback(() => apply({ ...DEFAULTS }), [apply]);
  return { ...state, clearAll };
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
  const { values, applied, apply, clearAll } = filters;

  const handleAppChange = useCallback(
    (next: string) => {
      apply({ ...values, app: next });
    },
    [apply, values],
  );

  const handleRangeApply = useCallback(
    (range: { start: number | null; end: number | null }) => {
      apply({ ...values, start: range.start, end: range.end });
    },
    [apply, values],
  );

  const chips: FilterChipDescriptor[] = [];
  if (applied.app) {
    chips.push({
      key: 'app',
      labelPrefix: 'app',
      labelValue: applied.app,
      onRemove: () => apply({ ...values, app: '' }),
    });
  }
  if (applied.start !== null && applied.end !== null) {
    chips.push({
      key: 'range',
      labelPrefix: 'range',
      labelValue: `${formatDate(applied.start, TRIGGER_FORMAT)} → ${formatDate(applied.end, TRIGGER_FORMAT)}`,
      onRemove: () => apply({ ...values, start: null, end: null }),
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
