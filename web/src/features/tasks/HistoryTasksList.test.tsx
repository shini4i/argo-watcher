import { render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';
import { HistoryTasksList } from './HistoryTasksList';
import { __testing } from './useTaskList';

const fetchTasks = vi.fn();
vi.mock('../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => vi.fn() }));

const renderPage = (initialEntry = '/history') => {
  const { wrapper } = createQueryClientWrapper();
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <HistoryTasksList />
    </MemoryRouter>,
    { wrapper },
  );
};

describe('HistoryTasksList', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    localStorage.clear();
    __testing.rememberedPages.clear();
    document.title = 'Original title';
  });

  it('titles the tab while mounted', () => {
    const { unmount } = renderPage();
    expect(document.title).toBe('History Tasks — Argo Watcher');

    unmount();
    expect(document.title).toBe('Original title');
  });

  it('says so when there is no history', async () => {
    renderPage();

    expect(await screen.findByText('No history yet')).toBeInTheDocument();
    expect(screen.getByText(/Adjust filters/)).toBeInTheDocument();
  });

  it('reads under the filters in the URL and the page size stored under its own key', async () => {
    localStorage.setItem('historyTasks.perPage', '50');
    renderPage('/history?app=checkout&startDate=1700000000&endDate=1700086400');

    await waitFor(() =>
      expect(fetchTasks).toHaveBeenCalledWith({
        filter: { app: 'checkout', start: 1700000000, end: 1700086400 },
        page: 1,
        perPage: 50,
      }),
    );
  });
});
