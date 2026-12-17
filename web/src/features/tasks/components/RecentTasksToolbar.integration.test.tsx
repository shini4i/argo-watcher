import { useEffect, useReducer } from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { TestRouter, routerReady } from '../../../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../../test/queryClientWrapper';
import { RecentTasksList } from '../RecentTasksList';
import { __testing } from '../useTaskList';

const identity = vi.fn<() => { identity?: { id: string; email?: string }; isPending: boolean }>();
const identityReaders = new Set<() => void>();
vi.mock('../../../auth/useSession', () => ({
  useIdentity: () => {
    const [, rerender] = useReducer((renders: number) => renders + 1, 0);
    useEffect(() => {
      identityReaders.add(rerender);
      return () => {
        identityReaders.delete(rerender);
      };
    }, []);
    return identity();
  },
}));

/** Reports a new identity to every component reading it, as the real hook does when one lands. */
const changeIdentity = (next: ReturnType<typeof identity>) =>
  act(() => {
    identity.mockReturnValue(next);
    identityReaders.forEach(rerender => rerender());
  });

type ListCall = { filter?: Record<string, unknown>; perPage: number };

const fetchTasks = vi.fn((_query: ListCall) => Promise.resolve({ data: [], total: 0 }));
vi.mock('../../../data/tasks', () => ({
  fetchTasks: (query: ListCall) => fetchTasks(query),
}));
vi.mock('../../../shared/providers/NotificationProvider', () => ({ useNotify: () => vi.fn() }));

/** Page size of the status-count query, whose filter never carries a status. */
const COUNT_PAGE_SIZE = 1000;

/**
 * @description Drives the real Recent page: filters, list query and status
 * counts together, so only this suite sees the filter the server is asked for.
 */
const renderToolbar = async (initialEntry: string) => {
  fetchTasks.mockClear();
  const { wrapper } = createQueryClientWrapper();
  const utils = render(
    <TestRouter initialEntries={[initialEntry]}>
      <RecentTasksList />
    </TestRouter>,
    { wrapper },
  );
  await routerReady();

  const listCalls = () => fetchTasks.mock.calls.filter(call => call[0].perPage !== COUNT_PAGE_SIZE);
  const filters = () => listCalls().map(call => call[0].filter ?? {});
  return { ...utils, listCalls, filters, lastFilter: () => filters().at(-1) ?? {} };
};

describe('RecentTasksToolbar on the real Recent page', () => {
  beforeEach(() => {
    localStorage.clear();
    __testing.rememberedPages.clear();
    identity.mockReset();
    identity.mockReturnValue({ identity: { id: 'u1', email: 'jane@example.com' }, isPending: false });
  });

  // The regression this suite exists for: the scope must not replace the filter
  // object that the app/search filters were just written into.
  it('keeps the app filter when the scope adds an author', async () => {
    const { lastFilter } = await renderToolbar('/tasks?app=checkout&scope=mine');

    await waitFor(() => {
      expect(lastFilter()).toMatchObject({ app: 'checkout', author: 'jane@example.com' });
    });
  });

  it('keeps the search term alongside the author', async () => {
    const { lastFilter } = await renderToolbar('/tasks?search=v1.2.3&scope=mine');

    await waitFor(() => {
      expect(lastFilter()).toMatchObject({ search: 'v1.2.3', author: 'jane@example.com' });
    });
  });

  it('keeps app, status and search together with the author', async () => {
    const { lastFilter } = await renderToolbar('/tasks?app=checkout&status=failed&search=nginx&scope=mine');

    await waitFor(() => {
      expect(lastFilter()).toMatchObject({
        app: 'checkout',
        status: 'failed',
        search: 'nginx',
        author: 'jane@example.com',
      });
    });
  });

  it('drops only the author when the reader switches to Everyone', async () => {
    const { lastFilter } = await renderToolbar('/tasks?app=checkout&scope=mine');
    await waitFor(() => expect(lastFilter()).toHaveProperty('author'));

    fireEvent.click(screen.getByRole('tab', { name: /Everyone/ }));

    await waitFor(() => {
      expect(lastFilter()).not.toHaveProperty('author');
      expect(lastFilter()).toMatchObject({ app: 'checkout' });
    });
  });

  it('sends no author in anonymous mode', async () => {
    identity.mockReturnValue({ identity: undefined, isPending: false });
    const { filters, lastFilter } = await renderToolbar('/tasks?app=checkout');

    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));
    for (const filter of filters()) {
      expect(filter).not.toHaveProperty('author');
    }
    expect(screen.queryByRole('tablist', { name: 'Deployment scope' })).toBeNull();
  });

  // A cold load resolves the identity after mount, so a Mine chosen earlier has
  // nothing to project onto until then; the author must land once it arrives.
  it('projects the author once a late-arriving identity resolves', async () => {
    identity.mockReturnValue({ identity: undefined, isPending: true });
    const { lastFilter } = await renderToolbar('/tasks?app=checkout&scope=mine');
    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));

    changeIdentity({ identity: { id: 'u1', email: 'jane@example.com' }, isPending: false });

    await waitFor(() => {
      expect(lastFilter()).toMatchObject({ app: 'checkout', author: 'jane@example.com' });
    });
  });

  it('sends no author for a signed-in reader who has not chosen a scope', async () => {
    const { filters, lastFilter } = await renderToolbar('/tasks?app=checkout');

    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));
    // Let any later apply land before asserting the author never appears — the
    // mount filter alone would settle too early to prove it.
    await new Promise(resolve => setTimeout(resolve, 150));

    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    for (const filter of filters()) {
      expect(filter).not.toHaveProperty('author');
    }
  });

  // The cold-load path every signed-in reader hits: the identity landing must
  // not be mistaken for a reason to scope the list.
  it('stays on Everyone when a late-arriving identity resolves', async () => {
    identity.mockReturnValue({ identity: undefined, isPending: true });
    const { filters, lastFilter } = await renderToolbar('/tasks?app=checkout');
    await waitFor(() => expect(lastFilter()).toMatchObject({ app: 'checkout' }));

    changeIdentity({ identity: { id: 'u1', email: 'jane@example.com' }, isPending: false });

    await waitFor(() =>
      expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute(
        'aria-selected',
        'true',
      ),
    );
    expect(lastFilter()).toMatchObject({ app: 'checkout' });
    for (const filter of filters()) {
      expect(filter).not.toHaveProperty('author');
    }
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull();
  });

  it('drops the author when the identity goes away', async () => {
    const { lastFilter } = await renderToolbar('/tasks?app=checkout&scope=mine');
    await waitFor(() => expect(lastFilter()).toHaveProperty('author'));

    changeIdentity({ identity: undefined, isPending: false });

    await waitFor(() => expect(lastFilter()).not.toHaveProperty('author'));
    expect(lastFilter()).toMatchObject({ app: 'checkout' });
    expect(screen.queryByRole('tablist', { name: 'Deployment scope' })).toBeNull();
  });

  // The choice is stored, never the address, so Mine must follow whoever is
  // signed in now rather than pinning the list to a previous reader.
  it('re-points Mine at the new identity when the user changes', async () => {
    const { lastFilter } = await renderToolbar('/tasks?scope=mine');
    await waitFor(() => expect(lastFilter()).toMatchObject({ author: 'jane@example.com' }));

    changeIdentity({ identity: { id: 'u2', email: 'sam@example.com' }, isPending: false });

    await waitFor(() => expect(lastFilter()).toMatchObject({ author: 'sam@example.com' }));
    expect(JSON.stringify(localStorage)).not.toContain('@example.com');
  });

  // Recent has no application picker: an app filter only ever arrives from a
  // link (an Overview card, a chip), so remembering it hides the rest of the
  // estate on the next visit for a filter the reader never chose.
  it('does not carry an app filter into a later unfiltered visit', async () => {
    const first = await renderToolbar('/tasks?app=checkout');
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ app: 'checkout' }));

    // Any apply mirrors every persisted field, so touch an unrelated filter —
    // this is what used to write the link's app filter to storage for good.
    fireEvent.click(screen.getByRole('tab', { name: /Failed/ }));
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ status: 'failed' }));
    first.unmount();

    const second = await renderToolbar('/tasks');
    await waitFor(() => expect(second.listCalls().length).toBeGreaterThan(0));
    await new Promise(resolve => setTimeout(resolve, 150));

    // The chip is what the reader sees; the filter is what the server is asked.
    expect(screen.queryByText(/Remove filter app/i)).toBeNull();
    expect(second.container.textContent).not.toContain('checkout');
    for (const filter of second.filters()) {
      expect(filter).not.toHaveProperty('app');
    }
  });

  // A shared link carries the sender's scope, not a choice the reader made, so
  // opening one must not leave Mine behind as the reader's default.
  it('does not carry a link-derived scope into a later unscoped visit', async () => {
    identity.mockReturnValue({ identity: undefined, isPending: true });
    const first = await renderToolbar('/tasks?scope=mine');
    await waitFor(() => expect(first.listCalls().length).toBeGreaterThan(0));

    changeIdentity({ identity: { id: 'u1', email: 'jane@example.com' }, isPending: false });
    await waitFor(() => expect(first.lastFilter()).toMatchObject({ author: 'jane@example.com' }));

    expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull();
    first.unmount();

    const second = await renderToolbar('/tasks');
    await waitFor(() => expect(second.listCalls().length).toBeGreaterThan(0));
    await new Promise(resolve => setTimeout(resolve, 150));

    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    for (const filter of second.filters()) {
      expect(filter).not.toHaveProperty('author');
    }
  });

  // The remembered pick is read under the page's own storage key, and only
  // this suite drives the real list query it has to reach.
  it('honours a remembered scope on an unscoped visit', async () => {
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    const { lastFilter } = await renderToolbar('/tasks');

    await waitFor(() => expect(lastFilter()).toMatchObject({ author: 'jane@example.com' }));
    expect(screen.getByRole('tab', { name: /Mine/ })).toHaveAttribute('aria-selected', 'true');
  });

  // Touching any other filter used to mirror every stored field, which turned the
  // link's scope into the reader's default on the first ordinary click.
  it('does not store a link-derived scope when an unrelated filter is applied', async () => {
    const { lastFilter } = await renderToolbar('/tasks?scope=mine');
    await waitFor(() => expect(lastFilter()).toMatchObject({ author: 'jane@example.com' }));

    fireEvent.click(screen.getByRole('tab', { name: /Failed/ }));
    await waitFor(() => expect(lastFilter()).toMatchObject({ status: 'failed' }));

    expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull();
  });

  it('settles to a bounded number of list queries', async () => {
    const { listCalls } = await renderToolbar('/tasks?app=checkout');

    await waitFor(() => expect(listCalls().length).toBeGreaterThan(0));
    await new Promise(resolve => setTimeout(resolve, 250));

    // A filter-write loop would climb without bound here.
    expect(listCalls().length).toBeLessThan(8);
  });

  // Search must reach the backend, not narrow the loaded page: a client-side
  // filter would only ever find tasks on the page the user is already looking at.
  it('sends a typed search term to the server', async () => {
    const { lastFilter } = await renderToolbar('/tasks');

    // jsdom reports a narrow viewport, where the input starts collapsed.
    fireEvent.click(await screen.findByLabelText('Open search'));
    fireEvent.change(await screen.findByLabelText('Search tasks'), {
      target: { value: 'checkout' },
    });

    // The timeout clears SearchInput's own debounce, which gates the commit.
    await waitFor(() => expect(lastFilter()).toMatchObject({ search: 'checkout' }), {
      timeout: 2000,
    });
  });

  it('keeps a trailing space while the reader pauses between words', async () => {
    const { lastFilter } = await renderToolbar('/tasks');

    fireEvent.click(await screen.findByLabelText('Open search'));
    const input = await screen.findByLabelText('Search tasks');
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: 'hello ' } });
    await waitFor(() => expect(lastFilter()).toMatchObject({ search: 'hello' }), { timeout: 2000 });

    expect(input).toHaveValue('hello ');

    // Dropping the chip still empties the box: that change came from outside it.
    fireEvent.click(screen.getByRole('button', { name: /Remove filter search/ }));
    await waitFor(() => expect(input).toHaveValue(''));
  });
});
