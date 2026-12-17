import { useEffect } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { ParsedLocation } from '@tanstack/react-router';
import { useLocation } from '@tanstack/react-router';
import { TestRouter, routerReady } from '../../../test/TestRouter';
import { describe, expect, it, vi, beforeEach } from 'vitest';
import { blockStorageAccess } from '../../../test/blockStorage';
import { RecentTasksToolbar, useRecentTaskFilters } from './RecentTasksToolbar';

// The refresh invalidates the task-list queries; that it reloads the table and
// the status counts together is pinned in useTaskList.test and the e2e suite.
const refreshMock = vi.fn();
// useIdentity is stubbed so a test can choose between the signed-in and
// anonymous shape of the toolbar.
const identityMock = vi.fn<() => { identity?: { id: string; email?: string }; isPending: boolean }>();

vi.mock('../useTaskList', () => ({ useRefreshTaskLists: () => refreshMock }));
vi.mock('../../../auth/useSession', () => ({ useIdentity: () => identityMock() }));

// Only the normalizer is still reached from here: the toolbar renders no
// application picker, and the mock keeps this suite off the Autocomplete.
vi.mock('./ApplicationFilter', () => ({
  normalizeApplicationFilterValue: (value?: string | null) => {
    if (typeof value !== 'string') return '';
    const trimmed = value.trim();
    if (!trimmed || trimmed.toLowerCase() === 'null') return '';
    return value;
  },
}));

vi.mock('./RefreshControl', () => ({
  RefreshControl: ({ onRefresh }: { onRefresh: () => void }) => (
    <button type="button" aria-label="refresh now" onClick={onRefresh}>
      refresh
    </button>
  ),
}));

vi.mock('./SearchInput', () => ({
  SearchInput: ({ value, onChange }: { value: string; onChange: (next: string) => void }) => (
    <input
      aria-label="search"
      data-testid="search-input"
      value={value}
      onChange={event => onChange(event.target.value)}
    />
  ),
}));

interface StatusTabsMockProps {
  value: string | null;
  onChange: (next: string | null) => void;
}

vi.mock('./StatusTabs', () => ({
  StatusTabs: ({ value, onChange }: StatusTabsMockProps) => (
    <div data-testid="status-tabs" data-value={value ?? ''}>
      <button type="button" onClick={() => onChange(null)}>
        all
      </button>
      <button type="button" onClick={() => onChange('failed')}>
        failed
      </button>
    </div>
  ),
}));

vi.mock('./TaskListContext', () => ({
  TaskListProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useTaskListContext: () => ({
    state: {
      pausedReasons: new Set<string>(),
      intervalSec: 30,
      lastRefetchedAt: 0,
    },
    pause: () => {},
    resume: () => {},
    setInterval: () => {},
    markRefetched: () => {},
  }),
}));

let capturedLocation: ParsedLocation | undefined;

const LocationObserver = () => {
  const location = useLocation();
  useEffect(() => {
    capturedLocation = location;
  }, [location]);
  return null;
};

/** Renders the toolbar under its own filter hook, printing the filter the list would read under. */
const Harness = () => {
  const filters = useRecentTaskFilters('recentTasks');
  return (
    <>
      <RecentTasksToolbar filters={filters} />
      <output data-testid="filter" data-filter={JSON.stringify(filters.filter)} />
    </>
  );
};

const renderToolbar = async (initialEntry: string) => {
  const view = render(
    <TestRouter initialEntries={[initialEntry]}>
      <LocationObserver />
      <Harness />
    </TestRouter>,
  );
  await routerReady();
  return view;
};

const listFilter = (): Record<string, unknown> =>
  JSON.parse(screen.getByTestId('filter').dataset.filter ?? '');

describe('RecentTasksToolbar', () => {
  beforeEach(() => {
    capturedLocation = undefined;
    localStorage.clear();
    refreshMock.mockReset();
    // Anonymous by default, so the pre-existing filter tests see the toolbar
    // without the scope control.
    identityMock.mockReset();
    identityMock.mockReturnValue({ identity: undefined, isPending: false });
  });

  // The URL is the only way in now that the picker is gone: the overview links
  // to `/tasks?app=<name>`, so hydration is the whole contract.
  it('hydrates the application filter from URL on mount', async () => {
    await renderToolbar('/tasks?app=alpha');
    await waitFor(() => {
      expect(listFilter()).toEqual({ app: 'alpha' });
    });
    expect(screen.getByText('alpha')).toBeInTheDocument();
  });

  it('offers no application picker, leaving search as the only typed filter', async () => {
    await renderToolbar('/tasks');

    expect(screen.queryByTestId('app-filter')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by application')).not.toBeInTheDocument();
  });

  it('removes the app param while preserving other params when the chip is cleared', async () => {
    await renderToolbar('/tasks?page=3&perPage=50&app=beta');

    await waitFor(() => expect(screen.getByText('beta')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /remove filter app beta/i }));

    await waitFor(() => {
      expect(listFilter()).toEqual({});
    });
    const params = new URLSearchParams(capturedLocation?.searchStr ?? '');
    expect(params.get('page')).toBe('3');
    expect(params.get('perPage')).toBe('50');
    expect(params.has('app')).toBe(false);
  });

  it('refreshes every task list on a manual refresh', async () => {
    await renderToolbar('/tasks');
    fireEvent.click(screen.getByRole('button', { name: /refresh now/i }));
    expect(refreshMock).toHaveBeenCalledTimes(1);
  });

  it('filters by status when a status tab is selected', async () => {
    await renderToolbar('/tasks');
    fireEvent.click(screen.getByRole('button', { name: 'failed' }));
    await waitFor(() => {
      expect(listFilter()).toEqual({ status: 'failed' });
    });
  });

  it('drops the status filter when "all" is selected', async () => {
    await renderToolbar('/tasks?status=failed');
    fireEvent.click(screen.getByRole('button', { name: 'all' }));
    await waitFor(() => {
      expect(listFilter()).toEqual({});
    });
  });

  it('hydrates the search term from the URL into the filter', async () => {
    await renderToolbar('/tasks?search=checkout');
    await waitFor(() => {
      expect(listFilter()).toEqual({ search: 'checkout' });
    });
  });

  it('renders the search term as a removable chip and clears it on remove', async () => {
    await renderToolbar('/tasks?search=checkout');

    const removeButton = screen.getByRole('button', { name: /remove filter search checkout/i });
    expect(screen.getByText(/search:/i)).toBeInTheDocument();
    expect(screen.getByText('checkout')).toBeInTheDocument();

    fireEvent.click(removeButton);
    await waitFor(() => {
      expect(listFilter()).toEqual({});
    });
    expect(capturedLocation?.searchStr).not.toContain('search=');
  });

  it('typing in the search box commits the term to the filter', async () => {
    await renderToolbar('/tasks');

    fireEvent.change(screen.getByTestId('search-input'), { target: { value: 'v1.2.3' } });

    await waitFor(() => {
      expect(listFilter()).toEqual({ search: 'v1.2.3' });
    });
  });

  it('clears the search term when "Clear all" is clicked', async () => {
    await renderToolbar('/tasks?app=alpha&search=alpha');

    fireEvent.click(screen.getByRole('button', { name: /clear all/i }));
    await waitFor(() => {
      expect(listFilter()).toEqual({});
    });
  });
});

describe('RecentTasksToolbar scope', () => {
  beforeEach(() => {
    capturedLocation = undefined;
    localStorage.clear();
    refreshMock.mockReset();
    identityMock.mockReset();
    identityMock.mockReturnValue({ identity: { id: 'u1', email: 'jane.doe@example.com' }, isPending: false });
  });

  it('defaults a signed-in user to every deployment', async () => {
    await renderToolbar('/tasks');

    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    expect(listFilter()).not.toHaveProperty('author');
  });

  it('restores a stored "mine" choice on the next visit', async () => {
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    await renderToolbar('/tasks');

    expect(screen.getByRole('tab', { name: /Mine/ })).toHaveAttribute('aria-selected', 'true');
    await waitFor(() => {
      expect(listFilter()).toEqual(expect.objectContaining({ author: 'jane.doe@example.com' }));
    });
  });

  // readScopeChoice runs while rendering, so an unguarded read would take the
  // list down instead of merely forgetting the scope.
  it('defaults to Everyone and still switches when storage is blocked', async () => {
    const restore = blockStorageAccess();
    try {
      await renderToolbar('/tasks');

      expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute(
        'aria-selected',
        'true',
      );

      fireEvent.click(screen.getByRole('tab', { name: /Mine/ }));

      await waitFor(() =>
        expect(listFilter()).toEqual(expect.objectContaining({ author: 'jane.doe@example.com' })),
      );
    } finally {
      restore();
    }
  });

  // A link asking for the whole estate wins the visit, but it is not a choice,
  // so it must leave the reader's own Mine standing for next time.
  it('lets a link ask for Everyone without erasing a stored "mine"', async () => {
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    await renderToolbar('/tasks?scope=everyone');

    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    expect(listFilter()).not.toHaveProperty('author');
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBe('mine');
  });

  // Dropping it from the URL would let the stored Mine take over mid-visit.
  it('keeps a link-derived Everyone over a stored "mine" when another filter is applied', async () => {
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    await renderToolbar('/tasks?scope=everyone');

    fireEvent.click(screen.getByRole('button', { name: 'failed' }));

    await waitFor(() => expect(listFilter()).toEqual({ status: 'failed' }));
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBe('mine');
  });

  // Releases up to 1.3.0 wrote `recentTasks.scope` for readers who never chose
  // it, so that key is not evidence of a choice and must not win the default.
  it('ignores a scope left behind by an earlier release', async () => {
    localStorage.setItem('recentTasks.scope', 'mine');
    await renderToolbar('/tasks');

    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    expect(listFilter()).not.toHaveProperty('author');
  });

  // Persisting the default would make it a "choice", which is what stopped the
  // previous default flip from reaching anyone.
  it('stores nothing when the scope is Everyone', async () => {
    await renderToolbar('/tasks');

    fireEvent.click(screen.getByRole('tab', { name: /Mine/ }));
    await waitFor(() => expect(localStorage.getItem('recentTasks.scopeChoice')).toBe('mine'));

    fireEvent.click(screen.getByRole('tab', { name: /Everyone/ }));
    await waitFor(() => expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull());
  });

  // A scope from a link is not a choice, so an apply the reader made for an
  // unrelated reason must not turn it into their remembered one.
  it('leaves a link-derived scope unwritten when another filter is applied', async () => {
    await renderToolbar('/tasks?scope=mine');

    fireEvent.click(screen.getByRole('button', { name: 'failed' }));

    await waitFor(() => expect(capturedLocation?.searchStr).toContain('status=failed'));
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull();
    expect(localStorage.getItem('recentTasks.app')).toBeNull();
    // The link still scopes the visit it was opened in.
    expect(listFilter()).toHaveProperty('author');
  });

  it('erases the remembered choice when everything is cleared', async () => {
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    await renderToolbar('/tasks?app=alpha');
    await screen.findByText(/jane\.doe@example\.com/);

    fireEvent.click(screen.getByRole('button', { name: /clear all/i }));

    await waitFor(() => expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull());
    expect(listFilter()).toEqual({});
    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    expect(capturedLocation?.searchStr).not.toContain('scope=');
  });

  it('hides the scope control and stays global in anonymous mode', async () => {
    identityMock.mockReturnValue({ identity: undefined, isPending: false });
    await renderToolbar('/tasks');

    expect(screen.queryByRole('tablist', { name: 'Deployment scope' })).toBeNull();
    expect(listFilter()).not.toHaveProperty('author');
  });

  // An OIDC deployment switched to anonymous, or the gap between sign-out and
  // sign-in, leaves a remembered Mine with no address behind it.
  it('ignores a remembered "mine" when there is no identity', async () => {
    identityMock.mockReturnValue({ identity: undefined, isPending: false });
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    await renderToolbar('/tasks');

    expect(screen.queryByRole('tablist', { name: 'Deployment scope' })).toBeNull();
    expect(screen.queryByText(/Remove filter author/i)).toBeNull();
    expect(listFilter()).not.toHaveProperty('author');
  });

  it('drops the author filter when the user switches back to Everyone', async () => {
    await renderToolbar('/tasks?scope=mine');

    fireEvent.click(screen.getByRole('tab', { name: /Everyone/ }));

    await waitFor(() => {
      expect(listFilter()).not.toHaveProperty('author');
    });
  });

  it('mirrors the scope into the URL so a view can be shared', async () => {
    await renderToolbar('/tasks');

    fireEvent.click(screen.getByRole('tab', { name: /Mine/ }));

    await waitFor(() => {
      expect(capturedLocation?.searchStr).toContain('scope=mine');
    });
  });

  // The address is derived from whoever is signed in now, never persisted, so a
  // restored "mine" cannot scope the list to a previous user.
  it('stores the choice, never the address', async () => {
    await renderToolbar('/tasks');

    fireEvent.click(screen.getByRole('tab', { name: /Mine/ }));

    await waitFor(() => expect(localStorage.getItem('recentTasks.scopeChoice')).toBe('mine'));
    expect(JSON.stringify(localStorage)).not.toContain('jane.doe@example.com');
  });

  it('shows the active scope as a removable chip', async () => {
    localStorage.setItem('recentTasks.scopeChoice', 'mine');
    await renderToolbar('/tasks?scope=mine');

    const chip = await screen.findByText(/jane\.doe@example\.com/);
    expect(chip).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Remove filter author/i }));
    await waitFor(() => {
      expect(listFilter()).not.toHaveProperty('author');
    });
    // Removing the chip is a scope decision, so it must be remembered as one.
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull();
  });

  it('scopes to the author without touching the search term', async () => {
    await renderToolbar('/tasks?scope=mine&search=checkout');

    await waitFor(() => {
      expect(listFilter()).toEqual({ search: 'checkout', author: 'jane.doe@example.com' });
    });
  });
});

describe('RecentTasksToolbar keyboard shortcuts', () => {
  beforeEach(() => {
    capturedLocation = undefined;
    localStorage.clear();
    refreshMock.mockReset();
    identityMock.mockReset();
    identityMock.mockReturnValue({ identity: { id: 'u1', email: 'jane.doe@example.com' }, isPending: false });
  });

  it('selects the All tab with "a"', async () => {
    await renderToolbar('/tasks?status=failed');

    fireEvent.keyDown(document, { key: 'a' });

    await waitFor(() => {
      expect(listFilter()).not.toHaveProperty('status');
    });
  });

  it('selects the In progress tab with "i"', async () => {
    await renderToolbar('/tasks');

    fireEvent.keyDown(document, { key: 'i' });

    await waitFor(() => {
      expect(listFilter().status).toBe('in progress');
    });
  });

  // "a" and "i" select outright; only "f" toggles, so there is always one key
  // that returns to the unfiltered list.
  it('does not toggle "i" back off on a second press', async () => {
    await renderToolbar('/tasks?status=in+progress');

    fireEvent.keyDown(document, { key: 'i' });

    await waitFor(() => {
      expect(listFilter().status).toBe('in progress');
    });
  });

  it('toggles the Failed tab with "f"', async () => {
    await renderToolbar('/tasks');

    fireEvent.keyDown(document, { key: 'f' });
    await waitFor(() => {
      expect(listFilter().status).toBe('failed');
    });

    fireEvent.keyDown(document, { key: 'f' });
    await waitFor(() => {
      expect(listFilter()).not.toHaveProperty('status');
    });
  });

  it('toggles the scope with "m"', async () => {
    await renderToolbar('/tasks');

    fireEvent.keyDown(document, { key: 'm' });
    await waitFor(() => expect(capturedLocation?.searchStr).toContain('scope=mine'));
    // The shortcut picks a scope like the pills do, so it is remembered too.
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBe('mine');

    // Everyone is the default, so it leaves the URL rather than naming itself.
    fireEvent.keyDown(document, { key: 'm' });
    await waitFor(() => expect(capturedLocation?.searchStr).not.toContain('scope='));
    expect(localStorage.getItem('recentTasks.scopeChoice')).toBeNull();
  });

  it('leaves a key alone while an input is focused', async () => {
    await renderToolbar('/tasks');
    const input = screen.getByTestId('search-input');
    input.focus();

    const searchBefore = capturedLocation?.searchStr;
    fireEvent.keyDown(input, { key: 'f' });

    expect(listFilter()).toEqual({});
    expect(capturedLocation?.searchStr).toBe(searchBefore);
  });

  it('leaves a key alone when a modifier is held', async () => {
    await renderToolbar('/tasks');

    const searchBefore = capturedLocation?.searchStr;
    fireEvent.keyDown(document, { key: 'f', ctrlKey: true });

    expect(listFilter()).toEqual({});
    expect(capturedLocation?.searchStr).toBe(searchBefore);
  });
});
