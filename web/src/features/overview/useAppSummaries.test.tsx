import { focusManager } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HttpError } from '../../data/httpError';
import { useAppSummaries } from './useAppSummaries';
import { WINDOW_SECONDS } from './types';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';

const newWrapper = () => createQueryClientWrapper().wrapper;

const httpClient = vi.fn();
vi.mock('../../data/httpClient', async importOriginal => ({
  ...(await importOriginal<typeof import('../../data/httpClient')>()),
  httpClient: (...args: unknown[]) => httpClient(...args),
}));

const signOutIfAccessDenied = vi.fn();
vi.mock('../../auth/useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

const ok = (body: unknown) => Promise.resolve({ data: body, status: 200, headers: {} as Headers });

const lastUrl = () => httpClient.mock.calls.at(-1)![0] as string;

const NOW_MS = Date.parse('2026-09-07T12:00:00Z');

describe('useAppSummaries', () => {
  beforeEach(() => {
    httpClient.mockReset();
    signOutIfAccessDenied.mockReset().mockResolvedValue(false);
    httpClient.mockImplementation(() => ok({ apps: [], total_apps: 0 }));
    // Date.now is pinned rather than the whole timer set: waitFor polls on real
    // timers, and faking them starves it.
    vi.spyOn(Date, 'now').mockReturnValue(NOW_MS);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('asks the backend for the selected window', async () => {
    renderHook(() => useAppSummaries('7d'), { wrapper: newWrapper() });

    await waitFor(() => expect(httpClient).toHaveBeenCalled());
    const params = new URL(lastUrl(), 'https://example.test').searchParams;
    const expected = Math.floor(NOW_MS / 1000) - WINDOW_SECONDS['7d'];
    expect(params.get('from_timestamp')).toBe(String(expected));
  });

  // Left open, the server ends the window at its own "now", which can count a
  // task that the History link, ending at the pinned time, then leaves out.
  it('bounds the request at the same end the History link uses', async () => {
    const { result } = renderHook(() => useAppSummaries('7d'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    const params = new URL(lastUrl(), 'https://example.test').searchParams;
    expect(params.get('to_timestamp')).toBe(String(result.current.range.end));
  });

  it('returns the apps the backend reports', async () => {
    httpClient.mockImplementation(() =>
      ok({ apps: [{ app: 'checkout', total: 3 }], total_apps: 1 }),
    );

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.apps).toHaveLength(1);
    expect(result.current.error).toBeNull();
  });

  // Rendering zeros after a failed aggregate would read as "all clear".
  it('treats a soft error in the body as a failure and keeps the list empty', async () => {
    httpClient.mockImplementation(() =>
      ok({ apps: [], total_apps: 0, error: 'failed to aggregate app summaries' }),
    );

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.error).toBeTruthy();
    expect(result.current.apps).toEqual([]);
  });

  it('reports a transport failure and clears stale rows', async () => {
    httpClient.mockImplementation(() => Promise.reject(new Error('network down')));

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.error).toBeInstanceOf(Error);
    expect(result.current.apps).toEqual([]);
  });

  // A failed refresh must not leave the last good counts under the error.
  it('clears the rows when a refetch fails after a success', async () => {
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));
    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await waitFor(() => expect(result.current.apps).toHaveLength(1));

    httpClient.mockImplementation(() => Promise.reject(new Error('network down')));
    await act(async () => {
      result.current.refetch();
    });

    await waitFor(() => expect(result.current.error).toBeInstanceOf(Error));
    expect(result.current.apps).toEqual([]);
    expect(result.current.isPending).toBe(false);

    // Retrying over that failure owes the same skeleton as a first load.
    httpClient.mockImplementation(() => new Promise(() => {}));
    act(() => {
      result.current.refetch();
    });

    await waitFor(() => expect(result.current.error).toBeNull());
    expect(result.current.isPending).toBe(true);
  });

  it('refetches on demand', async () => {
    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await waitFor(() => expect(httpClient).toHaveBeenCalledTimes(1));

    await act(async () => {
      result.current.refetch();
    });

    await waitFor(() => expect(httpClient).toHaveBeenCalledTimes(2));
  });

  it('refetches when the window changes', async () => {
    const { rerender } = renderHook(({ w }: { w: '24h' | '30d' }) => useAppSummaries(w), {
      wrapper: newWrapper(),
      initialProps: { w: '24h' as '24h' | '30d' },
    });
    await waitFor(() => expect(httpClient).toHaveBeenCalledTimes(1));

    rerender({ w: '30d' });

    await waitFor(() => expect(httpClient).toHaveBeenCalledTimes(2));
    const params = new URL(lastUrl(), 'https://example.test').searchParams;
    const expected = Math.floor(NOW_MS / 1000) - WINDOW_SECONDS['30d'];
    expect(params.get('from_timestamp')).toBe(String(expected));
  });

  // Clearing the rows for the round trip unmounted every section of the page,
  // which read as the whole overview blinking on each window switch.
  it('keeps the previous rows on screen while the next window loads', async () => {
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));

    const { result, rerender } = renderHook(
      ({ w }: { w: '24h' | '30d' }) => useAppSummaries(w),
      { wrapper: newWrapper(), initialProps: { w: '24h' as '24h' | '30d' } },
    );
    await waitFor(() => expect(result.current.apps).toHaveLength(1));

    let release: (value: unknown) => void = () => {};
    httpClient.mockImplementation(() => new Promise(resolve => { release = resolve; }));
    rerender({ w: '30d' });

    await waitFor(() => expect(result.current.isRefreshing).toBe(true));
    // The point of the change: rows stay, and the page never falls back to the
    // first-load skeletons it shows when there is nothing to display.
    expect(result.current.apps.map(app => app.app)).toEqual(['checkout']);
    expect(result.current.isPending).toBe(false);

    await act(async () => {
      release({ data: { apps: [{ app: 'payments' }], total_apps: 1 }, status: 200, headers: {} });
    });

    await waitFor(() => expect(result.current.apps.map(app => app.app)).toEqual(['payments']));
    expect(result.current.isRefreshing).toBe(false);
  });

  // An empty previous window would otherwise claim the next one is empty too.
  it('is pending, not empty, while the window after an empty one loads', async () => {
    const { result, rerender } = renderHook(
      ({ w }: { w: '24h' | '30d' }) => useAppSummaries(w),
      { wrapper: newWrapper(), initialProps: { w: '24h' as '24h' | '30d' } },
    );
    await waitFor(() => expect(result.current.isPending).toBe(false));

    httpClient.mockImplementation(() => new Promise(() => {}));
    rerender({ w: '30d' });

    expect(result.current.isPending).toBe(true);
  });

  // Leaving the previous error set kept the error screen up for the whole
  // retry, so Retry read as a dead button and invited repeated clicking.
  it('drops the previous error as soon as a retry starts', async () => {
    httpClient.mockImplementation(() => Promise.reject(new Error('network down')));

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await waitFor(() => expect(result.current.error).toBeInstanceOf(Error));

    httpClient.mockImplementation(() => new Promise(() => {}));
    act(() => {
      result.current.refetch();
    });

    await waitFor(() => expect(result.current.error).toBeNull());
    // Nothing to show while it runs, so the page owes the reader a skeleton
    // rather than the empty state it renders for a window with no deployments.
    expect(result.current.isPending).toBe(true);
    expect(result.current.isRefreshing).toBe(false);
  });

  it('reports the first load as pending, with nothing to show yet', async () => {
    httpClient.mockImplementation(() => new Promise(() => {}));

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });

    expect(result.current.isPending).toBe(true);
    expect(result.current.apps).toEqual([]);
  });

  // A late response from an abandoned window must not overwrite the current one.
  it('ignores an in-flight response once the window has moved on', async () => {
    const resolvers: Array<(value: unknown) => void> = [];
    httpClient.mockImplementation(() => new Promise(resolve => { resolvers.push(resolve); }));

    const { result, rerender } = renderHook(
      ({ w }: { w: '24h' | '30d' }) => useAppSummaries(w),
      { wrapper: newWrapper(), initialProps: { w: '24h' as '24h' | '30d' } },
    );
    await waitFor(() => expect(resolvers).toHaveLength(1));

    rerender({ w: '30d' });
    await waitFor(() => expect(resolvers).toHaveLength(2));

    // The 30d answer lands first, then the abandoned 24h one.
    await act(async () => {
      resolvers[1]({ data: { apps: [{ app: 'current' }], total_apps: 1 }, status: 200, headers: {} });
      resolvers[0]({ data: { apps: [{ app: 'stale' }], total_apps: 1 }, status: 200, headers: {} });
    });

    await waitFor(() => expect(result.current.apps.map(app => app.app)).toEqual(['current']));
    expect(result.current.range.start).toBe(Math.floor(NOW_MS / 1000) - WINDOW_SECONDS['30d']);
  });

  // The History link must span the exact range these rows were counted over,
  // or a click lands on a task list that disagrees with the card.
  it('reports the range the rows on screen were counted over', async () => {
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));

    const { result } = renderHook(() => useAppSummaries('7d'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.apps).toHaveLength(1));
    const nowSeconds = Math.floor(NOW_MS / 1000);
    expect(result.current.range).toEqual({
      start: nowSeconds - WINDOW_SECONDS['7d'],
      end: nowSeconds,
    });
  });

  it('keeps the previous range until the next window answers', async () => {
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));
    const { result, rerender } = renderHook(
      ({ w }: { w: '24h' | '30d' }) => useAppSummaries(w),
      { wrapper: newWrapper(), initialProps: { w: '24h' as '24h' | '30d' } },
    );
    await waitFor(() => expect(result.current.apps).toHaveLength(1));
    const nowSeconds = Math.floor(NOW_MS / 1000);

    let release: (value: unknown) => void = () => {};
    httpClient.mockImplementation(() => new Promise(resolve => { release = resolve; }));
    rerender({ w: '30d' });

    await waitFor(() => expect(result.current.isRefreshing).toBe(true));
    expect(result.current.range.start).toBe(nowSeconds - WINDOW_SECONDS['24h']);

    await act(async () => {
      release({ data: { apps: [{ app: 'payments' }], total_apps: 1 }, status: 200, headers: {} });
    });

    await waitFor(() => expect(result.current.range.start).toBe(nowSeconds - WINDOW_SECONDS['30d']));
  });

  it('shows the rows it already has on returning to a window, and refreshes them silently', async () => {
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));
    const { result, rerender } = renderHook(
      ({ w }: { w: '24h' | '30d' }) => useAppSummaries(w),
      { wrapper: newWrapper(), initialProps: { w: '24h' as '24h' | '30d' } },
    );
    await waitFor(() => expect(result.current.apps).toHaveLength(1));

    httpClient.mockImplementation(() => new Promise(() => {}));
    rerender({ w: '30d' });
    rerender({ w: '24h' });

    await waitFor(() => expect(httpClient).toHaveBeenCalledTimes(3));
    expect(result.current.apps).toHaveLength(1);
    expect(result.current.isRefreshing).toBe(false);
  });

  it('keeps the previous range when the next window fails', async () => {
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));
    const { result, rerender } = renderHook(
      ({ w }: { w: '24h' | '30d' }) => useAppSummaries(w),
      { wrapper: newWrapper(), initialProps: { w: '24h' as '24h' | '30d' } },
    );
    await waitFor(() => expect(result.current.apps).toHaveLength(1));

    httpClient.mockImplementation(() => Promise.reject(new Error('network down')));
    rerender({ w: '30d' });

    await waitFor(() => expect(result.current.error).toBeInstanceOf(Error));
    expect(result.current.range.start).toBe(Math.floor(NOW_MS / 1000) - WINDOW_SECONDS['24h']);
  });

  // A proxy's login page answers 200 with HTML; zeros would read as "all clear".
  it.each([
    ['JSON', undefined],
    ['a list of applications', {}],
  ])('treats a success without %s as a failure', async (_missing, body) => {
    httpClient.mockImplementation(() => ok(body));

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.error).toMatchObject({ status: 0 }));
  });

  it('repeats a refused read once the session was renewed', async () => {
    httpClient.mockImplementationOnce(() => Promise.reject(new HttpError('unauthorized', 401)));
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));

    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });

    await waitFor(() => expect(result.current.apps).toHaveLength(1));
    expect(signOutIfAccessDenied).toHaveBeenCalledTimes(1);
  });
});

describe('useAppSummaries refresh', () => {
  beforeEach(() => {
    httpClient.mockReset();
    signOutIfAccessDenied.mockReset().mockResolvedValue(false);
    httpClient.mockImplementation(() => ok({ apps: [{ app: 'checkout' }], total_apps: 1 }));
    vi.useFakeTimers();
  });

  afterEach(() => {
    focusManager.setFocused(undefined);
    vi.useRealTimers();
  });

  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

  it('reads again every minute without dimming or clearing the rows', async () => {
    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await advance(0);
    const firstEnd = result.current.range.end;

    let release: (value: unknown) => void = () => {};
    httpClient.mockImplementation(() => new Promise(resolve => { release = resolve; }));
    await advance(60_000);
    await advance(10);

    expect(httpClient).toHaveBeenCalledTimes(2);
    expect(result.current).toMatchObject({ isPending: false, isRefreshing: false });
    expect(result.current.apps).toHaveLength(1);

    release({ data: { apps: [], total_apps: 0 }, status: 200, headers: {} });
    await advance(0);
    expect(result.current.apps).toEqual([]);
    expect(result.current.range.end).toBeGreaterThanOrEqual(firstEnd + 60);
  });

  // A skeleton on every tick would make an empty estate blink.
  it('does not fall back to skeletons while an empty window refreshes', async () => {
    httpClient.mockImplementation(() => ok({ apps: [], total_apps: 0 }));
    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await advance(0);

    httpClient.mockImplementation(() => new Promise(() => {}));
    await advance(60_000);
    await advance(10);

    expect(httpClient).toHaveBeenCalledTimes(2);
    expect(result.current.isPending).toBe(false);
  });

  it('keeps the error up while a refresh runs, and recovers by itself', async () => {
    const { result } = renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await advance(0);
    httpClient.mockImplementation(() => Promise.reject(new Error('network down')));
    await advance(60_000);
    // The failure settles over a few more timer turns than an answer does.
    await advance(10);
    expect(result.current.error).toBeInstanceOf(Error);

    let release: (value: unknown) => void = () => {};
    httpClient.mockImplementation(() => new Promise(resolve => { release = resolve; }));
    await advance(60_000);
    await advance(10);
    expect(result.current).toMatchObject({ isPending: false, error: expect.any(Error) });

    release({ data: { apps: [{ app: 'checkout' }], total_apps: 1 }, status: 200, headers: {} });
    await advance(0);
    expect(result.current.error).toBeNull();
    expect(result.current.apps).toHaveLength(1);
  });

  it('pauses in a hidden tab, and reads at once when the reader returns', async () => {
    renderHook(() => useAppSummaries('24h'), { wrapper: newWrapper() });
    await advance(0);

    focusManager.setFocused(false);
    await advance(150_000);
    expect(httpClient).toHaveBeenCalledTimes(1);

    act(() => focusManager.setFocused(true));
    await advance(0);
    expect(httpClient).toHaveBeenCalledTimes(2);

    // Switching tabs back and forth must not repeat the aggregate each time.
    focusManager.setFocused(false);
    act(() => focusManager.setFocused(true));
    await advance(0);
    expect(httpClient).toHaveBeenCalledTimes(2);
  });
});
