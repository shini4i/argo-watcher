import type { DataProvider, Store } from 'react-admin';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AdminContext, memoryStore, testDataProvider } from 'react-admin';
import { Link, MemoryRouter, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { HistoryFilters } from './HistoryFilters';
import { RecentTasksToolbar } from './RecentTasksToolbar';
import { TaskListLayout } from './TaskListLayout';

const identity = vi.fn<() => { data?: { id: string; email?: string }; isLoading: boolean }>();
vi.mock('react-admin', async importOriginal => ({
  ...(await importOriginal<typeof import('react-admin')>()),
  useGetIdentity: () => identity(),
}));

type ListCall = { filter?: Record<string, unknown>; pagination?: { page: number; perPage: number } };

/** Stands in for TaskShow's Back button, which steps back through history. */
const TaskStub = () => {
  const navigate = useNavigate();
  return (
    <button type="button" onClick={() => navigate(-1)}>
      Back
    </button>
  );
};

/** Exposes the current URL so a test can assert what a copied link would carry. */
const LocationProbe = () => {
  const location = useLocation();
  return <div data-testid="location">{location.search}</div>;
};

const RECENT_KEY = 'navRecent';
const HISTORY_KEY = 'historyTasks';

/**
 * @description Mounts a task list and a task page on one router and one
 * react-admin store, so a test can walk list → VIEW → Back the way a reader
 * does, and see what the store keeps between visits.
 * @param initialEntry the URL the reader lands on
 * @param list which list to mount
 * @param store the react-admin store; share one across renders to model a later visit
 * @param total the row count the list reports, so pagination can offer more pages
 */
const renderList = (
  initialEntry: string,
  list: 'recent' | 'history',
  store: Store,
  total = 0,
) => {
  const getList = vi.fn((_resource: string, _params: ListCall) =>
    Promise.resolve({ data: Array.from({ length: Math.min(total, 25) }, (_, i) => ({ id: i })), total }),
  );
  const storeKey = list === 'recent' ? RECENT_KEY : HISTORY_KEY;
  const header =
    list === 'recent' ? <RecentTasksToolbar storageKey={RECENT_KEY} /> : <HistoryFilters />;
  const path = list === 'recent' ? '/' : '/history';

  const utils = render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <AdminContext
        dataProvider={testDataProvider({ getList: getList as unknown as DataProvider['getList'] })}
        store={store}
      >
        <LocationProbe />
        <Routes>
          <Route
            path={path}
            element={
              <TaskListLayout perPageStorageKey="nav.perPage" header={header} listProps={{ storeKey }}>
                <Link to="/task/1">View</Link>
              </TaskListLayout>
            }
          />
          <Route path="/task/:id" element={<TaskStub />} />
        </Routes>
      </AdminContext>
    </MemoryRouter>,
  );

  const filters = () => getList.mock.calls.map(call => call[1].filter ?? {});
  const lastPage = () => getList.mock.calls.at(-1)?.[1].pagination?.page;
  return { ...utils, getList, filters, lastPage, lastFilter: () => filters().at(-1) ?? {} };
};

const settle = () => new Promise(resolve => setTimeout(resolve, 150));

/**
 * @description Opens the task, steps Back, and waits for the remounted list to query again.
 * @param getList the list query mock, whose next call marks the list as back
 */
const viewAndBack = async (getList: { mock: { calls: unknown[] } }) => {
  fireEvent.click(await screen.findByRole('link', { name: 'View' }));
  const callsBeforeBack = getList.mock.calls.length;
  fireEvent.click(await screen.findByRole('button', { name: 'Back' }));
  await screen.findByRole('link', { name: 'View' });
  await waitFor(() => expect(getList.mock.calls.length).toBeGreaterThan(callsBeforeBack));
  await settle();
};

describe('task lists across VIEW → Back', () => {
  beforeEach(() => {
    localStorage.clear();
    identity.mockReset();
    identity.mockReturnValue({ data: { id: 'u1', email: 'jane@example.com' }, isLoading: false });
  });

  // The field report: a list store written by an earlier build or link holds a
  // top-level `app`, and the list put it back in the URL for Back to find.
  it('does not resurrect an app left in the list store', async () => {
    const store = memoryStore({
      [RECENT_KEY]: { app: 'abc', filter: {}, sort: 'created', order: 'DESC', page: 1, perPage: 25 },
    });
    const { filters, getList } = renderList('/', 'recent', store);
    await settle();

    await viewAndBack(getList);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    // The toolbar alone owns the URL: none of react-admin's own params may appear there.
    const search = screen.getByTestId('location').textContent ?? '';
    for (const param of ['app=', 'filter=', 'displayedFilters=', 'page=']) {
      expect(search).not.toContain(param);
    }
    for (const filter of filters()) {
      expect(filter).not.toHaveProperty('app');
    }
  });

  it('keeps a link-derived app out of the list store', async () => {
    const store = memoryStore();
    const first = renderList('/?app=checkout', 'recent', store);
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ app: 'checkout' }));
    fireEvent.click(screen.getByRole('tab', { name: /Failed/ }));
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ status: 'failed' }));
    await settle();
    first.unmount();

    const second = renderList('/', 'recent', store);
    await settle();
    await viewAndBack(second.getList);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    for (const filter of second.filters()) {
      expect(filter).not.toHaveProperty('app');
    }
  });

  it('keeps a removed app chip removed after Back', async () => {
    const { lastFilter, getList } = renderList('/?app=checkout', 'recent', memoryStore());
    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));

    fireEvent.click(screen.getByRole('button', { name: /Remove filter app checkout/i }));
    await waitFor(() => expect(lastFilter()).not.toHaveProperty('app'));
    await settle();
    expect(screen.getByTestId('location').textContent).not.toContain('app=');

    await viewAndBack(getList);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    expect(lastFilter()).not.toHaveProperty('app');
  });

  it('returns to the filters the reader set', async () => {
    const { lastFilter, getList } = renderList('/', 'recent', memoryStore());
    fireEvent.click(await screen.findByRole('tab', { name: /Failed/ }));
    await waitFor(() => expect(lastFilter()).toMatchObject({ status: 'failed' }));
    await settle();

    await viewAndBack(getList);

    expect(lastFilter()).toMatchObject({ status: 'failed' });
    expect(screen.getByRole('tab', { name: /Failed/ })).toHaveAttribute('aria-selected', 'true');
  });

  // The page lives only in the react-admin store under the list's storeKey.
  it('returns to the page the reader was on', async () => {
    const { lastPage, getList } = renderList('/', 'recent', memoryStore(), 60);
    fireEvent.click(await screen.findByRole('button', { name: 'ra.navigation.next' }));
    await waitFor(() => expect(lastPage()).toBe(2));

    await viewAndBack(getList);

    expect(lastPage()).toBe(2);
    expect(screen.getByTestId('location').textContent).not.toContain('page=');
  });

  // The Overview card's link into History.
  it('keeps an Overview link filter across Back on History', async () => {
    const { lastFilter, getList } = renderList(
      '/history?app=checkout&startDate=1700000000&endDate=1700086400',
      'history',
      memoryStore(),
    );
    await waitFor(() =>
      expect(lastFilter()).toMatchObject({ app: 'checkout', start: 1700000000, end: 1700086400 }),
    );

    await viewAndBack(getList);

    expect(lastFilter()).toMatchObject({ app: 'checkout', start: 1700000000, end: 1700086400 });
  });

  it('keeps a removed History app chip removed after Back', async () => {
    const { lastFilter, getList } = renderList('/history?app=checkout', 'history', memoryStore());
    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));

    fireEvent.click(screen.getByRole('button', { name: /Remove filter app checkout/i }));
    await waitFor(() => expect(lastFilter()).not.toHaveProperty('app'));
    await settle();

    await viewAndBack(getList);

    expect(screen.queryByRole('button', { name: /Remove filter app/i })).toBeNull();
    expect(lastFilter()).not.toHaveProperty('app');
  });
});
