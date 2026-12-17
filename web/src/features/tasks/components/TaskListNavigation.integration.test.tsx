import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useLocation, useRouter } from '@tanstack/react-router';
import { TestRouter, routerReady } from '../../../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { HistoryTasksList } from '../HistoryTasksList';
import { RecentTasksList } from '../RecentTasksList';
import { __testing } from '../useTaskList';

const identity = vi.fn<() => { identity?: { id: string; email?: string }; isPending: boolean }>();
vi.mock('../../../auth/useSession', () => ({ useIdentity: () => identity() }));

type ListCall = { filter?: Record<string, unknown>; page: number; perPage: number };

const fetchTasks = vi.fn((_query: ListCall) => Promise.resolve({ data: [] as unknown[], total: 0 }));
vi.mock('../../../data/tasks', () => ({
  fetchTasks: (query: ListCall) => fetchTasks(query),
}));
vi.mock('../../../shared/providers/NotificationProvider', () => ({ useNotify: () => vi.fn() }));

/** Page size of the status-count query, which is not the list's own read. */
const COUNT_PAGE_SIZE = 1000;

/** Stands in for TaskShow's Back button, which steps back through history. */
const TaskStub = () => {
  const { history } = useRouter();
  return (
    <button type="button" onClick={() => history.back()}>
      Back
    </button>
  );
};

/** Exposes the current URL so a test can assert what a copied link would carry. */
const LocationProbe = () => {
  const location = useLocation();
  return <div data-testid="location">{location.searchStr}</div>;
};

/**
 * @description Mounts a task list and a task page on one router, so a test
 * can walk list → VIEW → Back the way a reader does.
 * @param initialEntry the URL the reader lands on
 * @param list which list to mount
 * @param total the row count the list reports, so pagination can offer more pages
 */
const renderList = async (initialEntry: string, list: 'recent' | 'history', total = 1) => {
  fetchTasks.mockReset();
  fetchTasks.mockImplementation(({ page }: ListCall) =>
    Promise.resolve({
      // Two rows are enough to page and click through; `total` alone drives the pagination.
      data: Array.from({ length: Math.min(total, 2) }, (_, i) => ({
        id: `task-${page}-${i}`,
        app: `app-${i}`,
        created: 1_700_000_000,
        images: [],
      })),
      total,
    }),
  );
  const page =
    list === 'recent' ? { '/tasks': RecentTasksList } : { '/history': HistoryTasksList };

  const utils = render(
    <QueryClientProvider client={new QueryClient()}>
      <TestRouter initialEntries={[initialEntry]} pages={{ ...page, '/task/$id': TaskStub }}>
        <LocationProbe />
      </TestRouter>
    </QueryClientProvider>,
  );
  await routerReady();

  const listCalls = () => fetchTasks.mock.calls.filter(call => call[0].perPage !== COUNT_PAGE_SIZE);
  const filters = () => listCalls().map(call => call[0].filter ?? {});
  const lastPage = () => listCalls().at(-1)?.[0].page;
  return { ...utils, listCalls, filters, lastPage, lastFilter: () => filters().at(-1) ?? {} };
};

const settle = () => new Promise(resolve => setTimeout(resolve, 150));

/**
 * @description Opens the task, steps Back, and waits for the remounted list to query again.
 * @param listCalls the list's reads so far, whose next one marks the list as back
 */
const viewAndBack = async (listCalls: () => unknown[]) => {
  fireEvent.click((await screen.findAllByRole('link', { name: 'View' }))[0]);
  const callsBeforeBack = listCalls().length;
  fireEvent.click(await screen.findByRole('button', { name: 'Back' }));
  await screen.findAllByRole('link', { name: 'View' });
  await waitFor(() => expect(listCalls().length).toBeGreaterThan(callsBeforeBack));
  await settle();
};

describe('task lists across VIEW → Back', () => {
  beforeEach(() => {
    localStorage.clear();
    __testing.rememberedPages.clear();
    identity.mockReset();
    identity.mockReturnValue({ identity: { id: 'u1', email: 'jane@example.com' }, isPending: false });
  });

  // The field report: a list store written by an earlier build or link holds a
  // top-level `app`, and the list put it back in the URL for Back to find.
  it('does not resurrect an app left in the list store', async () => {
    localStorage.setItem('RaStore.recentTasks', JSON.stringify({ app: 'abc', filter: {}, sort: 'created', order: 'DESC', page: 1, perPage: 25 }));
    const { filters, listCalls } = await renderList('/tasks', 'recent');
    await settle();

    await viewAndBack(listCalls);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    // The toolbar alone owns the URL: no list param may appear there.
    const search = screen.getByTestId('location').textContent ?? '';
    for (const param of ['app=', 'filter=', 'displayedFilters=', 'page=']) {
      expect(search).not.toContain(param);
    }
    for (const filter of filters()) {
      expect(filter).not.toHaveProperty('app');
    }
  });

  it('keeps a link-derived app out of a later visit', async () => {
    const first = await renderList('/tasks?app=checkout', 'recent');
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ app: 'checkout' }));
    fireEvent.click(screen.getByRole('tab', { name: /Failed/ }));
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ status: 'failed' }));
    await settle();
    first.unmount();

    const second = await renderList('/tasks', 'recent');
    await settle();
    await viewAndBack(second.listCalls);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    for (const filter of second.filters()) {
      expect(filter).not.toHaveProperty('app');
    }
  });

  it('keeps a removed app chip removed after Back', async () => {
    const { lastFilter, listCalls } = await renderList('/tasks?app=checkout', 'recent');
    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));

    fireEvent.click(screen.getByRole('button', { name: /Remove filter app checkout/i }));
    await waitFor(() => expect(lastFilter()).not.toHaveProperty('app'));
    await settle();
    expect(screen.getByTestId('location').textContent).not.toContain('app=');

    await viewAndBack(listCalls);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    expect(lastFilter()).not.toHaveProperty('app');
  });

  it('returns to the filters the reader set', async () => {
    const { lastFilter, listCalls } = await renderList('/tasks', 'recent');
    fireEvent.click(await screen.findByRole('tab', { name: /Failed/ }));
    await waitFor(() => expect(lastFilter()).toMatchObject({ status: 'failed' }));
    await settle();

    await viewAndBack(listCalls);

    expect(lastFilter()).toMatchObject({ status: 'failed' });
    expect(screen.getByRole('tab', { name: /Failed/ })).toHaveAttribute('aria-selected', 'true');
  });

  // The URL carries no page, so it comes back from memory.
  it('returns to the page the reader was on', async () => {
    const { lastPage, listCalls } = await renderList('/tasks', 'recent', 60);
    fireEvent.click(await screen.findByRole('button', { name: 'Go to next page' }));
    await waitFor(() => expect(lastPage()).toBe(2));
    // The second page's rows replace the first's, so click a link that will stay mounted.
    await waitFor(() =>
      expect(screen.getAllByRole('link', { name: 'View' })[0]).toHaveAttribute('href', '/task/task-2-0'),
    );

    await viewAndBack(listCalls);

    expect(lastPage()).toBe(2);
    expect(screen.getByTestId('location').textContent).not.toContain('page=');
  });

  // The Overview card's link into History.
  it('keeps an Overview link filter across Back on History', async () => {
    const { lastFilter, listCalls } = await renderList(
      '/history?app=checkout&startDate=1700000000&endDate=1700086400',
      'history',
    );
    await waitFor(() =>
      expect(lastFilter()).toMatchObject({ app: 'checkout', start: 1700000000, end: 1700086400 }),
    );

    await viewAndBack(listCalls);

    expect(lastFilter()).toMatchObject({ app: 'checkout', start: 1700000000, end: 1700086400 });
  });

  it('keeps a removed History app chip removed after Back', async () => {
    const { lastFilter, listCalls } = await renderList('/history?app=checkout', 'history');
    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));

    fireEvent.click(screen.getByRole('button', { name: /Remove filter app checkout/i }));
    await waitFor(() => expect(lastFilter()).not.toHaveProperty('app'));
    await settle();

    await viewAndBack(listCalls);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    expect(lastFilter()).not.toHaveProperty('app');
  });
});
