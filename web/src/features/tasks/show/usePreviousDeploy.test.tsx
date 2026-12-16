import { renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Task } from '../../../data/types';
import { createQueryClientWrapper } from '../../../test/queryClientWrapper';
import { usePreviousDeploy } from './usePreviousDeploy';

const fetchTasks = vi.fn();
vi.mock('../../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));

const signOutIfAccessDenied = vi.fn();
vi.mock('../../../auth/useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

const task = (id: string, created: number): Task => ({
  id,
  app: 'demo',
  author: 'alice',
  project: 'demo',
  created,
  updated: created + 60,
  images: [],
});

const respondWith = (tasks: Task[]) => fetchTasks.mockResolvedValue({ data: tasks, total: tasks.length });

type FetchParams = { page: number; perPage: number; filter: Record<string, number | string> };
const lastParams = () => fetchTasks.mock.calls.at(-1)![0] as FetchParams;

const render = (app: string | undefined, created: number | null) =>
  renderHook(() => usePreviousDeploy(app, 'current', created), {
    wrapper: createQueryClientWrapper().wrapper,
  });

describe('usePreviousDeploy', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    signOutIfAccessDenied.mockReset();
    signOutIfAccessDenied.mockResolvedValue(false);
    respondWith([]);
  });

  it('reaches past the provider default 24h window', async () => {
    render('demo', 1000);

    await waitFor(() => expect(fetchTasks).toHaveBeenCalled());
    expect(lastParams().filter.app).toBe('demo');
    // Bounded, not unbounded: GetTasks counts before it pages and `tasks` has
    // no index on `app`, so an open-ended `from` scans the whole table.
    expect(lastParams().filter.from).toBe(1000 - 90 * 24 * 60 * 60);
  });

  it('asks only for tasks up to this one, so newer deploys cannot fill the page', async () => {
    render('demo', 1000);

    await waitFor(() => expect(fetchTasks).toHaveBeenCalled());
    expect(lastParams().filter.to).toBe(1000);
    expect(lastParams()).toMatchObject({ page: 1, perPage: 5 });
  });

  it('skips the query when there is no app to scope it to', () => {
    render(undefined, 1000);

    expect(fetchTasks).not.toHaveBeenCalled();
  });

  it('skips the query before the current task has a timestamp', () => {
    render('demo', null);

    expect(fetchTasks).not.toHaveBeenCalled();
  });

  it('returns the newest task older than the one being viewed', async () => {
    respondWith([task('newer', 3000), task('current', 2000), task('older', 1000), task('oldest', 500)]);

    const { result } = render('demo', 2000);
    await waitFor(() => expect(result.current?.id).toBe('older'));
  });

  it('never returns the task being viewed', async () => {
    respondWith([task('current', 2000)]);

    const { result } = render('demo', 2000);
    await waitFor(() => expect(fetchTasks).toHaveBeenCalled());
    expect(result.current).toBeNull();
  });

  it('returns null when every candidate is newer', async () => {
    respondWith([task('newer', 5000), task('newest', 6000)]);

    const { result } = render('demo', 2000);
    await waitFor(() => expect(fetchTasks).toHaveBeenCalled());
    expect(result.current).toBeNull();
  });

  // The upper bound is inclusive, so a burst of same-second deploys is the only
  // thing that can crowd the page; the predecessor still has to be found past it.
  it('looks past same-second siblings of the task being viewed', async () => {
    respondWith([task('sibling-a', 2000), task('current', 2000), task('sibling-b', 2000), task('older', 1500)]);

    const { result } = render('demo', 2000);
    await waitFor(() => expect(result.current?.id).toBe('older'));
  });

  it('sends a refused read through the sign-out check', async () => {
    const denied = Object.assign(new Error('expired'), { status: 401 });
    fetchTasks.mockRejectedValue(denied);

    render('demo', 2000);

    await waitFor(() => expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied));
  });
});
