import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { RelativeTime } from './RelativeTime';

describe('RelativeTime', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-04-27T12:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('renders how long ago the instant was', () => {
    const ts = Math.floor(new Date('2026-04-27T11:56:00Z').getTime() / 1000);
    render(<RelativeTime value={ts} />);
    expect(screen.getByText('4 minutes ago')).toBeInTheDocument();
  });

  it('advances as time passes without new props', () => {
    const ts = Math.floor(new Date('2026-04-27T11:56:00Z').getTime() / 1000);
    render(<RelativeTime value={ts} />);

    act(() => {
      vi.advanceTimersByTime(60_000);
    });

    expect(screen.getByText('5 minutes ago')).toBeInTheDocument();
  });

  it('refreshes every ten seconds, not every second', () => {
    const ts = Math.floor(new Date('2026-04-27T11:55:05Z').getTime() / 1000);
    render(<RelativeTime value={ts} />);
    expect(screen.getByText('4 minutes ago')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(5_000);
    });
    expect(screen.getByText('4 minutes ago')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(5_000);
    });
    expect(screen.getByText('5 minutes ago')).toBeInTheDocument();
  });
});
