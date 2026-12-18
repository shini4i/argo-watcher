import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import * as timeUtils from '../utils/time';
import { blockStorageAccess } from '../../test/blockStorage';
import { TimezoneProvider, useTimezone } from './TimezoneProvider';

const wrapper = ({ children }: { children: ReactNode }) => <TimezoneProvider>{children}</TimezoneProvider>;

describe('TimezoneProvider', () => {
  beforeEach(() => {
    globalThis.window?.localStorage?.clear();
  });

  it('initializes from localStorage and persists timezone changes', () => {
    globalThis.window?.localStorage?.setItem('argo-watcher:timezone', 'local');

    const { result } = renderHook(() => useTimezone(), { wrapper });
    expect(result.current.timezone).toBe('local');

    act(() => result.current.setTimezone('utc'));
    expect(globalThis.window?.localStorage?.getItem('argo-watcher:timezone')).toBe('utc');
  });

  // This provider wraps the app and reads the stored mode while rendering, so
  // an unguarded read in a browser that blocks storage is a blank page.
  it('still provides a timezone when the browser blocks storage', () => {
    const restore = blockStorageAccess();

    try {
      const { result } = renderHook(() => useTimezone(), { wrapper });
      expect(result.current.timezone).toBe('utc');

      act(() => result.current.setTimezone('local'));
      expect(result.current.timezone).toBe('local');
    } finally {
      restore();
    }
  });

  it('formats dates using UTC vs local options', () => {
    const formatSpy = vi.spyOn(timeUtils, 'formatDateTime').mockReturnValue('formatted');
    const { result } = renderHook(() => useTimezone(), { wrapper });

    result.current.formatDate(123, { month: 'short' });
    expect(formatSpy).toHaveBeenCalledWith(123, undefined, expect.objectContaining({ timeZone: 'UTC' }));

    act(() => result.current.setTimezone('local'));
    result.current.formatDate(456);
    expect(formatSpy).toHaveBeenLastCalledWith(
      456,
      undefined,
      expect.not.objectContaining({ timeZone: 'UTC' }),
    );

    formatSpy.mockRestore();
  });

  it('formats with exactly the fields a caller asks for', () => {
    const { result } = renderHook(() => useTimezone(), { wrapper });
    const clock: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false };

    expect(result.current.formatDate(Date.UTC(2025, 0, 2, 3, 4, 5), clock)).toBe('03:04:05');
    expect(result.current.formatDate(Date.UTC(2025, 0, 2, 3, 4, 5))).toBe('02 Jan 2025, 03:04:05');
  });

  it('formats with exactly the requested fields outside the provider too', () => {
    const { result } = renderHook(() => useTimezone());
    const date: Intl.DateTimeFormatOptions = { day: '2-digit', month: 'short', year: 'numeric' };

    expect(result.current.formatDate(Date.UTC(2025, 0, 2, 3, 4, 5), date)).toBe('02 Jan 2025');
  });

  it('falls back to UTC formatter when used outside provider', () => {
    const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const originalDev = import.meta.env.DEV;
    (import.meta.env as Record<string, unknown>).DEV = true;

    const { result } = renderHook(() => useTimezone());
    expect(result.current.timezone).toBe('utc');

    act(() => result.current.setTimezone('local'));
    expect(warnSpy).toHaveBeenCalled();

    const output = result.current.formatDate(789);
    expect(typeof output).toBe('string');

    (import.meta.env as Record<string, unknown>).DEV = originalDev;
    warnSpy.mockRestore();
  });
});
