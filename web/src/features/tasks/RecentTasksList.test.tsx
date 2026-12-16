import { render, screen, waitFor } from '@testing-library/react';
import { TestRouter, routerReady } from '../../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';
import { RecentTasksList } from './RecentTasksList';
import { __testing } from './useTaskList';

const fetchTasks = vi.fn();
vi.mock('../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => vi.fn() }));
vi.mock('../../auth/useSession', () => ({
  useIdentity: () => ({ identity: { id: 'user-1', email: 'jane@example.com' }, isPending: false }),
}));

const renderPage = async () => {
  const { wrapper } = createQueryClientWrapper();
  const view = render(
    <TestRouter>
      <RecentTasksList />
    </TestRouter>,
    { wrapper },
  );
  await routerReady();
  return view;
};

describe('RecentTasksList', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    localStorage.clear();
    __testing.rememberedPages.clear();
    document.title = 'Original recent title';
  });

  it('titles the tab while mounted', async () => {
    const { unmount } = await renderPage();
    expect(document.title).toBe('Recent Tasks — Argo Watcher');

    unmount();
    expect(document.title).toBe('Original recent title');
  });

  it('says so when no task has been recorded yet', async () => {
    await renderPage();

    expect(await screen.findByText('No recent tasks so far…')).toBeInTheDocument();
    expect(screen.getByText(/Kick off a deployment/)).toBeInTheDocument();
  });

  it('reads 25 rows a page unless another size is stored under its own key', async () => {
    await renderPage();
    await waitFor(() => expect(fetchTasks).toHaveBeenCalledWith({ filter: {}, page: 1, perPage: 25 }));

    localStorage.setItem('recentTasks.perPage', '50');
    await renderPage();
    await waitFor(() => expect(fetchTasks).toHaveBeenCalledWith({ filter: {}, page: 1, perPage: 50 }));
  });

  it('shows the toolbar and the keyboard-shortcut hint', async () => {
    fetchTasks.mockResolvedValue({ data: [{ id: 't1', app: 'demo', created: 1, images: [] }], total: 1 });
    await renderPage();

    expect(screen.getByRole('tablist', { name: 'Status filter' })).toBeInTheDocument();
    expect(await screen.findByText('1-1 of 1')).toBeInTheDocument();
    // The hint names each key in a <kbd>; a signed-in reader also gets the scope key.
    const keys = Array.from(document.querySelectorAll('kbd')).map(key => key.textContent);
    expect(keys).toEqual(['/', 'a', 'i', 'f', 'm']);
  });
});
