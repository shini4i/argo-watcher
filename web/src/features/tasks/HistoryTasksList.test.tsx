import { render, screen, waitFor } from '@testing-library/react';
import { TestRouter, routerReady } from '../../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';
import { HistoryTasksList } from './HistoryTasksList';
import { __testing } from './useTaskList';

const fetchTasks = vi.fn();
vi.mock('../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => vi.fn() }));

const renderPage = async (initialEntry = '/history') => {
  const { wrapper } = createQueryClientWrapper();
  const view = render(
    <TestRouter initialEntries={[initialEntry]}>
      <HistoryTasksList />
    </TestRouter>,
    { wrapper },
  );
  await routerReady();
  return view;
};

describe('HistoryTasksList', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    localStorage.clear();
    __testing.rememberedPages.clear();
    document.title = 'Original title';
  });

  it('titles the tab while mounted', async () => {
    const { unmount } = await renderPage();
    expect(document.title).toBe('History Tasks — Argo Watcher');

    unmount();
    expect(document.title).toBe('Original title');
  });

  it('names the default window when it holds no deployments', async () => {
    await renderPage();

    expect(await screen.findByText('No deployments in the last 24 hours')).toBeInTheDocument();
    expect(screen.getByText(/Pick a longer date range/)).toBeInTheDocument();
  });

  it('reads under the filters in the URL and the page size stored under its own key', async () => {
    localStorage.setItem('historyTasks.perPage', '50');
    await renderPage('/history?app=checkout&startDate=1700000000&endDate=1700086400');

    await waitFor(() =>
      expect(fetchTasks).toHaveBeenCalledWith({
        filter: { app: 'checkout', start: 1700000000, end: 1700086400 },
        page: 1,
        perPage: 50,
      }),
    );
  });
});
