import { renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../../test/queryClientWrapper';
import { useTask } from './useTask';

const fetchTask = vi.fn();
vi.mock('../../../data/tasks', () => ({
  fetchTask: (...args: unknown[]) => fetchTask(...args),
}));

const signOutIfAccessDenied = vi.fn();
vi.mock('../../../auth/useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

describe('useTask', () => {
  beforeEach(() => {
    fetchTask.mockReset();
    signOutIfAccessDenied.mockReset();
    signOutIfAccessDenied.mockResolvedValue(false);
  });

  it('loads the task for the given id', async () => {
    fetchTask.mockResolvedValue({ id: 'abc', app: 'demo' });
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTask('abc'), { wrapper });

    await waitFor(() => expect(result.current.data).toEqual({ id: 'abc', app: 'demo' }));
    expect(fetchTask).toHaveBeenCalledWith('abc');
  });

  it('polls every 10 seconds while the task is in progress, and stops once it is not', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      fetchTask
        .mockResolvedValueOnce({ id: 'abc', status: 'in progress' })
        .mockResolvedValue({ id: 'abc', status: 'deployed' });
      const { wrapper } = createQueryClientWrapper();

      const { result } = renderHook(() => useTask('abc'), { wrapper });
      await waitFor(() => expect(result.current.data?.status).toBe('in progress'));
      expect(fetchTask).toHaveBeenCalledTimes(1);

      await vi.advanceTimersByTimeAsync(10_000);
      await waitFor(() => expect(result.current.data?.status).toBe('deployed'));
      expect(fetchTask).toHaveBeenCalledTimes(2);

      await vi.advanceTimersByTimeAsync(30_000);
      expect(fetchTask).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not query without an id', () => {
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTask(undefined), { wrapper });

    expect(fetchTask).not.toHaveBeenCalled();
    expect(result.current.isLoading).toBe(false);
  });

  // The page names a 404 as "not found" at once; retrying would hold it on a
  // spinner for the whole backoff.
  it('reports a failure on the first attempt, without retrying', async () => {
    fetchTask.mockImplementation(() => Promise.reject(Object.assign(new Error('missing'), { status: 404 })));
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTask('abc'), { wrapper });

    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(fetchTask).toHaveBeenCalledTimes(1);
    expect((result.current.error as { status?: number }).status).toBe(404);
  });

  it('sends a refused read through the sign-out check', async () => {
    const denied = Object.assign(new Error('expired'), { status: 401 });
    fetchTask.mockImplementation(() => Promise.reject(denied));
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTask('abc'), { wrapper });

    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied);
  });
});
