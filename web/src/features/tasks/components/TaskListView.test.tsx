import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { TestRouter, routerReady } from '../../../test/TestRouter';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HttpError } from '../../../data/httpError';
import { createQueryClientWrapper } from '../../../test/queryClientWrapper';
import type { TaskListQueryFilter } from '../../../data/tasks';
import { __testing, useTaskList } from '../useTaskList';
import { TaskListView } from './TaskListView';

const fetchTasks = vi.fn();
vi.mock('../../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));

const signOutIfAccessDenied = vi.fn();
vi.mock('../../../auth/useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

const notify = vi.fn();
vi.mock('../../../shared/providers/NotificationProvider', () => ({
  useNotify: () => notify,
}));

const tasks = (count: number, from = 1) =>
  Array.from({ length: count }, (_, index) => ({
    id: `task-${from + index}`,
    app: `app-${from + index}`,
    author: 'e2e',
    project: 'proj',
    created: 1_700_000_000,
    updated: 1_700_000_030,
    images: [],
    status: 'deployed',
  }));

const providerUnavailable = () =>
  new HttpError('authentication provider unavailable', 503, {
    status: 'authentication provider unavailable',
    error: 'token validation failed',
  });

const onClearFilters = vi.fn();

const Harness = ({ filter }: { filter: TaskListQueryFilter }) => {
  const list = useTaskList({
    stateKey: 'test',
    perPageStorageKey: 'test.perPage',
    defaultPerPage: 25,
    filter,
  });
  return (
    <TaskListView
      list={list}
      filter={filter}
      onClearFilters={onClearFilters}
      header={<button type="button">Date filter</button>}
      emptyComponent={<div data-testid="empty-state" />}
    />
  );
};

const renderList = async (filter: TaskListQueryFilter = {}) => {
  const { wrapper, queryClient } = createQueryClientWrapper();
  const utils = render(
    <TestRouter>
      <Harness filter={filter} />
    </TestRouter>,
    { wrapper },
  );
  await routerReady();
  return { ...utils, queryClient };
};

const viewLinks = () => screen.queryAllByRole('link', { name: 'View' });

describe('TaskListView', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    signOutIfAccessDenied.mockReset();
    signOutIfAccessDenied.mockResolvedValue(false);
    notify.mockReset();
    onClearFilters.mockReset();
    localStorage.clear();
    __testing.rememberedPages.clear();
  });

  afterEach(() => vi.unstubAllGlobals());

  it('lists the rows of the first page under the header', async () => {
    fetchTasks.mockResolvedValue({ data: tasks(2), total: 2 });
    await renderList();

    expect(screen.getByRole('button', { name: 'Date filter' })).toBeInTheDocument();
    await waitFor(() => expect(viewLinks()).toHaveLength(2));
    expect(screen.getByRole('columnheader', { name: 'Application' })).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: 'app-1' })).toBeInTheDocument();
  });

  it('shows a placeholder table, not the empty state, until the first page lands', async () => {
    fetchTasks.mockReturnValue(new Promise(() => {}));
    await renderList();

    expect(screen.getByRole('table')).toBeInTheDocument();
    expect(viewLinks()).toHaveLength(0);
    expect(screen.queryByTestId('empty-state')).not.toBeInTheDocument();
  });

  it('renders the empty placeholder alongside the header when there are no rows and no filters', async () => {
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    await renderList();

    expect(await screen.findByTestId('empty-state')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Date filter' })).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('offers to clear the filters when a filtered list comes back empty', async () => {
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    await renderList({ app: 'demo' });

    fireEvent.click(await screen.findByRole('button', { name: 'Clear filters' }));

    expect(onClearFilters).toHaveBeenCalledTimes(1);
    expect(screen.getByText('No tasks match the active filters')).toBeInTheDocument();
    expect(screen.queryByTestId('empty-state')).not.toBeInTheDocument();
  });

  it('names the identity-provider outage when the server refuses every read with 503', async () => {
    fetchTasks.mockRejectedValue(providerUnavailable());
    await renderList();

    await screen.findByText('Argo Watcher cannot verify your session');
    expect(screen.getByText(/could not reach the identity provider/)).toBeInTheDocument();
    // The remedy is the half that stops a pointless re-login, so pin it too.
    expect(screen.getByText(/OIDC issuer is reachable/)).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
    expect(screen.queryByTestId('empty-state')).not.toBeInTheDocument();
  });

  it('reports an aborted request as an unreachable server', async () => {
    fetchTasks.mockRejectedValue(new HttpError('Request timed out', 0));
    await renderList();

    await screen.findByText('Could not reach the Argo Watcher server');
    expect(screen.queryByTestId('empty-state')).not.toBeInTheDocument();
  });

  // History persists its filters, so a returning user hits an outage with filters set.
  // The outage must win over the "adjust your filters" empty state.
  it('shows the error state even when filters are active', async () => {
    fetchTasks.mockRejectedValue(providerUnavailable());
    await renderList({ app: 'demo', start: 1, end: 2 });

    await screen.findByText('Argo Watcher cannot verify your session');
    expect(screen.queryByText('No tasks match the active filters')).not.toBeInTheDocument();
  });

  // Retry reloads the status counts too, which share the task-list key.
  it('Retry refetches every task list and recovers', async () => {
    fetchTasks.mockRejectedValueOnce(providerUnavailable());
    fetchTasks.mockResolvedValue({ data: tasks(2), total: 2 });
    const { queryClient } = await renderList();
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries');

    fireEvent.click(await screen.findByRole('button', { name: 'Retry' }));

    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['tasks'] });
    await waitFor(() => expect(viewLinks()).toHaveLength(2));
  });

  it('keeps the loaded rows when a refresh fails', async () => {
    fetchTasks.mockResolvedValueOnce({ data: tasks(2), total: 2 });
    fetchTasks.mockRejectedValue(providerUnavailable());
    const { queryClient } = await renderList();
    await waitFor(() => expect(viewLinks()).toHaveLength(2));

    await queryClient.invalidateQueries({ queryKey: ['tasks'] });

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(viewLinks()).toHaveLength(2);
    expect(screen.queryByText('Argo Watcher cannot verify your session')).not.toBeInTheDocument();
  });

  it('pages through the list with the page controls', async () => {
    fetchTasks.mockImplementation(({ page }: { page: number }) =>
      Promise.resolve({ data: tasks(page === 1 ? 25 : 10, (page - 1) * 25 + 1), total: 35 }),
    );
    await renderList();
    expect(await screen.findByText('1-25 of 35')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Go to next page' }));

    expect(await screen.findByText('26-35 of 35')).toBeInTheDocument();
    await waitFor(() => expect(viewLinks()).toHaveLength(10));
  });

  it('offers the page sizes and remembers the one picked', async () => {
    fetchTasks.mockResolvedValue({ data: tasks(25), total: 60 });
    await renderList();
    await screen.findByText('1-25 of 60');

    fireEvent.mouseDown(screen.getByRole('combobox', { name: /Rows per page/ }));
    const options = within(screen.getByRole('listbox')).getAllByRole('option');
    expect(options.map(option => option.textContent)).toEqual(['10', '25', '50', '100']);
    fireEvent.click(options[0]);

    await waitFor(() => expect(fetchTasks).toHaveBeenLastCalledWith({ filter: {}, page: 1, perPage: 10 }));
    expect(localStorage.getItem('test.perPage')).toBe('10');
  });

  it('drops the page-size picker and the numbered buttons on a narrow screen', async () => {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query.includes('max-width'),
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
    fetchTasks.mockResolvedValue({ data: tasks(25), total: 60 });
    await renderList();
    await screen.findByText('1-25 of 60');

    expect(screen.queryByRole('combobox', { name: /Rows per page/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Go to page 2' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Go to next page' }));
    expect(await screen.findByText('26-50 of 60')).toBeInTheDocument();
  });

  it('shows no page controls for an empty list', async () => {
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    await renderList();
    await screen.findByTestId('empty-state');

    expect(screen.queryByRole('combobox', { name: /Rows per page/ })).not.toBeInTheDocument();
  });
});
