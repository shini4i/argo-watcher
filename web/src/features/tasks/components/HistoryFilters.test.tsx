import { useEffect } from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { ParsedLocation } from '@tanstack/react-router';
import { useLocation, useNavigate } from '@tanstack/react-router';
import { TestRouter, routerReady } from '../../../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { blockStorageAccess } from '../../../test/blockStorage';
import type { Task } from '../../../data/types';
import { HistoryFilters, useHistoryTaskFilters } from './HistoryFilters';

vi.mock('./ApplicationFilter', () => ({
  ApplicationFilter: ({ value, onChange }: { value: string; onChange: (next: string) => void }) => (
    <input
      aria-label="Application"
      data-testid="app-filter"
      value={value}
      onChange={event => onChange(event.target.value)}
    />
  ),
  normalizeApplicationFilterValue: (value?: string | null) => {
    if (typeof value !== 'string') return '';
    const trimmed = value.trim();
    if (!trimmed || trimmed.toLowerCase() === 'null') return '';
    return value;
  },
}));

interface DateRangePickerMockProps {
  value: { start: number | null; end: number | null };
  onApply: (next: { start: number | null; end: number | null }) => void;
}

vi.mock('./dateRange/DateRangePicker', () => ({
  DateRangePicker: ({ value, onApply }: DateRangePickerMockProps) => (
    <div data-testid="date-range">
      <span data-testid="date-start">{value.start ?? ''}</span>
      <span data-testid="date-end">{value.end ?? ''}</span>
      <button
        type="button"
        onClick={() => onApply({ start: 1700000000, end: 1700100000 })}
      >
        choose-range
      </button>
      <button
        type="button"
        onClick={() => onApply({ start: null, end: null })}
      >
        clear-range
      </button>
    </div>
  ),
}));

vi.mock('../../../shared/providers/TimezoneProvider', () => ({
  useTimezone: () => ({
    timezone: 'utc',
    formatDate: (ts: number) => `ts-${ts}`,
  }),
}));

const sampleTasks: Task[] = [
  { id: '1', created: 1, updated: 2, app: 'alpha', author: 'alice', project: 'proj', images: [] },
];

let capturedLocation: ParsedLocation | undefined;
/** Opens History as the top bar's link does, without a search. */
let openHistory: () => Promise<void>;

const LocationObserver = () => {
  const location = useLocation();
  const navigate = useNavigate();
  useEffect(() => {
    openHistory = () => act(() => navigate({ to: '/history', search: {} }));
  }, [navigate]);
  useEffect(() => {
    capturedLocation = location;
  }, [location]);
  return null;
};

/** Renders the toolbar under its own filter hook, printing the filter the list would read under. */
const Harness = () => {
  const filters = useHistoryTaskFilters();
  return (
    <>
      <HistoryFilters filters={filters} records={sampleTasks} />
      <output data-testid="filter" data-filter={JSON.stringify(filters.filter)} />
    </>
  );
};

const renderFilters = async (initialEntry: string) => {
  const view = render(
    <TestRouter initialEntries={[initialEntry]}>
      <LocationObserver />
      <Harness />
    </TestRouter>,
  );
  await routerReady();
  return view;
};

const listFilter = () => JSON.parse(screen.getByTestId('filter').dataset.filter ?? '');

describe('HistoryFilters', () => {
  beforeEach(() => {
    capturedLocation = undefined;
    localStorage.clear();
  });

  it('hydrates the filter from URL query parameters on mount', async () => {
    await renderFilters('/history?startDate=1700000000&endDate=1700100000&app=demo');
    await waitFor(() => {
      expect(listFilter()).toEqual({ app: 'demo', start: 1700000000, end: 1700100000 });
    });
  });

  it('commits the application filter immediately and syncs URL params', async () => {
    await renderFilters('/history?page=2');
    const appInput = screen.getByTestId('app-filter') as HTMLInputElement;

    fireEvent.change(appInput, { target: { value: 'alpha' } });

    await waitFor(() => {
      expect(listFilter()).toEqual({ app: 'alpha' });
    });
    const params = new URLSearchParams(capturedLocation?.searchStr ?? '');
    expect(params.get('page')).toBe('2');
    expect(params.get('app')).toBe('alpha');
  });

  it('commits a date range when the picker fires Apply', async () => {
    await renderFilters('/history');

    fireEvent.click(screen.getByRole('button', { name: 'choose-range' }));

    await waitFor(() => {
      expect(listFilter()).toEqual({ start: 1700000000, end: 1700100000 });
    });
    const params = new URLSearchParams(capturedLocation?.searchStr ?? '');
    expect(params.get('startDate')).toBe('1700000000');
    expect(params.get('endDate')).toBe('1700100000');
  });

  it('shows active filter chips and clears the range when the chip is removed', async () => {
    await renderFilters('/history?startDate=1700000000&endDate=1700100000');
    expect(await screen.findByText(/range:/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Remove filter range/ }));

    await waitFor(() => {
      expect(listFilter()).toEqual({});
    });
    const params = new URLSearchParams(capturedLocation?.searchStr ?? '');
    expect(params.has('startDate')).toBe(false);
    expect(params.has('endDate')).toBe(false);
  });

  it('Clear all wipes both the range and app filters', async () => {
    await renderFilters('/history?startDate=1700000000&endDate=1700100000&app=alpha');

    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }));

    await waitFor(() => {
      expect(listFilter()).toEqual({});
    });
    const params = new URLSearchParams(capturedLocation?.searchStr ?? '');
    expect(params.has('app')).toBe(false);
    expect(params.has('startDate')).toBe(false);
    expect(params.has('endDate')).toBe(false);
  });

  it('restores the filters picked on an earlier visit', async () => {
    localStorage.setItem('historyTasks.app', 'beta');
    localStorage.setItem('historyTasks.start', '1700000000');

    await renderFilters('/history');

    expect(listFilter()).toEqual({ app: 'beta', start: 1700000000 });
  });

  it('lets a link win over a remembered filter without replacing it', async () => {
    localStorage.setItem('historyTasks.app', 'stored');

    await renderFilters('/history?app=linked');

    expect(listFilter()).toEqual({ app: 'linked' });
    expect(localStorage.getItem('historyTasks.app')).toBe('stored');
  });

  it('remembers only the filter that was changed on a linked page', async () => {
    localStorage.setItem('historyTasks.app', 'stored');
    await renderFilters('/history?app=linked&startDate=100&endDate=200');

    fireEvent.change(screen.getByTestId('app-filter'), { target: { value: 'other' } });
    await waitFor(() => expect(listFilter()).toEqual({ app: 'other', start: 100, end: 200 }));
    expect(localStorage.getItem('historyTasks.app')).toBe('other');
    expect(localStorage.getItem('historyTasks.start')).toBeNull();
    expect(localStorage.getItem('historyTasks.end')).toBeNull();
  });

  it('keeps the remembered app when a range is picked on a linked page', async () => {
    localStorage.setItem('historyTasks.app', 'stored');
    await renderFilters('/history?app=linked');

    fireEvent.click(screen.getByRole('button', { name: 'choose-range' }));
    await waitFor(() => expect(localStorage.getItem('historyTasks.start')).toBe('1700000000'));
    expect(listFilter()).toMatchObject({ app: 'linked' });
    expect(localStorage.getItem('historyTasks.app')).toBe('stored');
  });

  it('drops a linked range when History is opened again in the same session', async () => {
    await renderFilters('/history?startDate=100&endDate=200');
    fireEvent.change(screen.getByTestId('app-filter'), { target: { value: 'other' } });
    await waitFor(() => expect(listFilter()).toEqual({ app: 'other', start: 100, end: 200 }));

    await openHistory();

    await waitFor(() => expect(listFilter()).toEqual({ app: 'other' }));
  });

  it('keeps a remembered filter in the URL and the session when another one changes', async () => {
    localStorage.setItem('historyTasks.app', 'beta');
    await renderFilters('/history');

    fireEvent.click(screen.getByRole('button', { name: 'choose-range' }));
    await waitFor(() => expect(capturedLocation?.searchStr).toContain('startDate=1700000000'));
    expect(capturedLocation?.searchStr).toContain('app=beta');

    await openHistory();

    await waitFor(() => expect(listFilter()).toEqual({ app: 'beta', start: 1700000000, end: 1700100000 }));
  });

  it('remembers a picked range, and forgets it once removed', async () => {
    await renderFilters('/history');

    fireEvent.click(screen.getByRole('button', { name: 'choose-range' }));
    await waitFor(() => expect(localStorage.getItem('historyTasks.start')).toBe('1700000000'));
    expect(localStorage.getItem('historyTasks.end')).toBe('1700100000');

    fireEvent.click(screen.getByRole('button', { name: /Remove filter range/ }));
    await waitFor(() => expect(listFilter()).toEqual({}));
    expect(localStorage.getItem('historyTasks.start')).toBeNull();
    expect(localStorage.getItem('historyTasks.end')).toBeNull();
  });

  it('still filters when storage is blocked', async () => {
    const restore = blockStorageAccess();
    try {
      await renderFilters('/history');
      fireEvent.change(screen.getByTestId('app-filter'), { target: { value: 'alpha' } });

      await waitFor(() => expect(listFilter()).toEqual({ app: 'alpha' }));
      await waitFor(() => expect(capturedLocation?.searchStr).toBe('?app=alpha'));
    } finally {
      restore();
    }
  });
});
