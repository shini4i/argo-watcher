import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useNowTicker } from './useNowTicker';

describe('useNowTicker', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-04-27T12:00:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('advances every second while enabled', () => {
    const { result } = renderHook(() => useNowTicker(true));
    const start = result.current;

    act(() => {
      vi.advanceTimersByTime(1000);
    });

    expect(result.current).toBe(start + 1000);
  });

  it('advances at a custom interval', () => {
    const { result } = renderHook(() => useNowTicker(true, 10_000));
    const start = result.current;

    act(() => {
      vi.advanceTimersByTime(9_999);
    });
    expect(result.current).toBe(start);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe(start + 10_000);
  });

  it('keeps the last value while disabled', () => {
    const { result } = renderHook(() => useNowTicker(false));
    const start = result.current;

    act(() => {
      vi.advanceTimersByTime(5000);
    });

    expect(result.current).toBe(start);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('stops its interval on unmount', () => {
    const { unmount } = renderHook(() => useNowTicker(true));
    expect(vi.getTimerCount()).toBe(1);

    unmount();

    expect(vi.getTimerCount()).toBe(0);
  });
});
