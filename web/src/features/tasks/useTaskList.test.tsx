import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';
import { __testing, TASK_LISTS_KEY, useTaskList, type TaskListOptions } from './useTaskList';

const fetchTasks = vi.fn();
vi.mock('../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));

const signOutIfAccessDenied = vi.fn();
vi.mock('../../auth/useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

const notify = vi.fn();
vi.mock('../../shared/providers/NotificationProvider', () => ({
  useNotify: () => notify,
}));

const rows = (count: number) => Array.from({ length: count }, (_, index) => ({ id: `t${index}` }));

const options = (overrides: Partial<TaskListOptions> = {}): TaskListOptions => ({
  stateKey: 'list',
  perPageStorageKey: 'list.perPage',
  defaultPerPage: 25,
  filter: {},
  ...overrides,
});

describe('useTaskList', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    fetchTasks.mockResolvedValue({ data: rows(25), total: 60 });
    signOutIfAccessDenied.mockReset();
    signOutIfAccessDenied.mockResolvedValue(false);
    notify.mockReset();
    localStorage.clear();
    __testing.rememberedPages.clear();
  });

  it('reads the first page with the given filter and the default page size', async () => {
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTaskList(options({ filter: { app: 'demo' } })), { wrapper });

    await waitFor(() => expect(result.current.total).toBe(60));
    expect(result.current.data).toHaveLength(25);
    expect(fetchTasks).toHaveBeenCalledWith({ filter: { app: 'demo' }, page: 1, perPage: 25 });
  });

  it('starts from the stored page size and stores a new one', async () => {
    localStorage.setItem('list.perPage', '50');
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTaskList(options()), { wrapper });
    expect(result.current.perPage).toBe(50);

    act(() => result.current.setPerPage(10));

    expect(localStorage.getItem('list.perPage')).toBe('10');
    await waitFor(() => expect(fetchTasks).toHaveBeenLastCalledWith({ filter: {}, page: 1, perPage: 10 }));
  });

  it('returns to the first page when the page size changes', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useTaskList(options()), { wrapper });
    act(() => result.current.setPage(2));
    await waitFor(() => expect(result.current.page).toBe(2));

    act(() => result.current.setPerPage(10));

    expect(result.current.page).toBe(1);
  });

  it('returns to the first page when the filter changes', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result, rerender } = renderHook((props: TaskListOptions) => useTaskList(props), {
      wrapper,
      initialProps: options(),
    });
    act(() => result.current.setPage(2));
    expect(result.current.page).toBe(2);

    rerender(options({ filter: { status: 'failed' } }));

    expect(result.current.page).toBe(1);
  });

  it('forgets the old page once the filter has changed', () => {
    const { wrapper } = createQueryClientWrapper();
    const { result, rerender } = renderHook((props: TaskListOptions) => useTaskList(props), {
      wrapper,
      initialProps: options(),
    });
    act(() => result.current.setPage(3));

    rerender(options({ filter: { status: 'failed' } }));
    rerender(options());

    expect(result.current.page).toBe(1);
  });

  // Back from a task remounts the list; the URL carries no page, so the page
  // has to come back from memory.
  it('restores the page on a remount under the same filter', () => {
    const { wrapper } = createQueryClientWrapper();
    const first = renderHook(() => useTaskList(options({ filter: { app: 'demo' } })), { wrapper });
    act(() => first.result.current.setPage(3));
    first.unmount();

    const second = renderHook(() => useTaskList(options({ filter: { app: 'demo' } })), { wrapper });

    expect(second.result.current.page).toBe(3);
  });

  it('does not restore the page under a different filter', () => {
    const { wrapper } = createQueryClientWrapper();
    const first = renderHook(() => useTaskList(options({ filter: { app: 'demo' } })), { wrapper });
    act(() => first.result.current.setPage(3));
    first.unmount();

    const second = renderHook(() => useTaskList(options({ filter: { app: 'other' } })), { wrapper });

    expect(second.result.current.page).toBe(1);
  });

  it('keeps the pages of different lists apart', () => {
    const { wrapper } = createQueryClientWrapper();
    const recent = renderHook(() => useTaskList(options({ stateKey: 'recent' })), { wrapper });
    act(() => recent.result.current.setPage(3));

    const history = renderHook(() => useTaskList(options({ stateKey: 'history' })), { wrapper });

    expect(history.result.current.page).toBe(1);
  });

  // A refresh can shrink the list under the reader, e.g. tasks ageing out of
  // the default window; an empty page past the end would read as "no tasks".
  it('starts over on page 1 when the list shrinks below the current page', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useTaskList(options()), { wrapper });
    await waitFor(() => expect(result.current.total).toBe(60));
    fetchTasks.mockResolvedValue({ data: [], total: 30 });

    act(() => result.current.setPage(3));

    await waitFor(() => expect(result.current.page).toBe(1));
  });

  it('keeps the previous rows on screen while the next page loads', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useTaskList(options()), { wrapper });
    await waitFor(() => expect(result.current.data).toHaveLength(25));
    fetchTasks.mockReturnValue(new Promise(() => {}));

    act(() => result.current.setPage(2));

    expect(result.current.isPending).toBe(false);
    expect(result.current.data).toHaveLength(25);
  });

  it('reports a failure on the first attempt, as a notification too', async () => {
    fetchTasks.mockRejectedValue(Object.assign(new Error('database exploded'), { status: 500 }));
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useTaskList(options()), { wrapper });

    await waitFor(() => expect(result.current.error).toBeTruthy());
    expect(fetchTasks).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith('database exploded', { type: 'error' });
  });

  it.each([401, 403])('sends a refused read (%i) through the sign-out check', async status => {
    const denied = Object.assign(new Error('refused'), { status });
    fetchTasks.mockRejectedValue(denied);
    const { wrapper } = createQueryClientWrapper();

    renderHook(() => useTaskList(options()), { wrapper });

    await waitFor(() => expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied));
    // Signing out shows its own toast; a second one would only repeat it.
    expect(notify).not.toHaveBeenCalled();
  });

  it('is refreshed by invalidating the task-list key', async () => {
    const { wrapper, queryClient } = createQueryClientWrapper();
    const { result } = renderHook(() => useTaskList(options()), { wrapper });
    await waitFor(() => expect(result.current.total).toBe(60));

    await act(() => queryClient.invalidateQueries({ queryKey: TASK_LISTS_KEY }));

    expect(fetchTasks).toHaveBeenCalledTimes(2);
  });
});
