import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TimeCell } from './TimeCell';

const formatDateMock = vi.fn();
const formatRelativeTimeMock = vi.fn();

vi.mock('../../../shared/providers/TimezoneProvider', () => ({
  useTimezone: () => ({ formatDate: formatDateMock }),
}));

vi.mock('../../../shared/utils/time', () => ({
  formatRelativeTime: (value: number) => formatRelativeTimeMock(value),
}));

describe('TimeCell', () => {
  beforeEach(() => {
    formatDateMock.mockReset();
    formatDateMock.mockImplementation(() => 'formatted');
    formatRelativeTimeMock.mockReset();
    formatRelativeTimeMock.mockImplementation((value: number) => `relative-${value}`);
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-04-27T12:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('renders an em-dash when ts is missing', () => {
    render(<TimeCell ts={null} mode="date" />);
    expect(screen.getByText('—')).toBeInTheDocument();
  });

  it('renders the full date with year and seconds in "date" mode', () => {
    const ts = Math.floor(new Date('2026-04-27T14:12:08Z').getTime() / 1000);
    render(<TimeCell ts={ts} mode="date" />);

    const passed = formatDateMock.mock.calls[0][1] as Intl.DateTimeFormatOptions;
    expect(passed.year).toBe('numeric');
    expect(passed.second).toBe('2-digit');
    expect(screen.getByText('formatted')).toBeInTheDocument();
    expect(screen.queryByText(`relative-${ts}`)).toBeNull();
  });

  it('renders the relative-to-now string in "relative" mode', () => {
    const ts = Math.floor(new Date('2026-04-27T14:12:08Z').getTime() / 1000);
    render(<TimeCell ts={ts} mode="relative" />);

    expect(formatDateMock).not.toHaveBeenCalled();
    expect(screen.getByText(`relative-${ts}`)).toBeInTheDocument();
  });

  it('re-renders the relative string as time passes without new props', () => {
    formatRelativeTimeMock.mockImplementation((value: number) => {
      return `relative-${value}-at-${Date.now()}`;
    });
    const ts = Math.floor(new Date('2026-04-27T11:56:00Z').getTime() / 1000);
    render(<TimeCell ts={ts} mode="relative" />);
    const before = Date.now();
    expect(screen.getByText(`relative-${ts}-at-${before}`)).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(10_000);
    });

    expect(screen.getByText(`relative-${ts}-at-${before + 10_000}`)).toBeInTheDocument();
  });
});
