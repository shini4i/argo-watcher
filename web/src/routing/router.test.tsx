import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createMemoryHistory } from '@tanstack/react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '../App';
import { createAppRouter } from './router';

const { checkAuth, topBarRenders, overview } = vi.hoisted(() => ({
  checkAuth: vi.fn(() => Promise.resolve()),
  topBarRenders: vi.fn(),
  overview: { broken: false },
}));

vi.mock('../auth/authProvider', () => ({ authProvider: { checkAuth } }));
vi.mock('../layout/components/AppTopBar', () => ({
  AppTopBar: () => {
    topBarRenders();
    return <div data-testid="top-bar" />;
  },
}));
vi.mock('../features/tasks/RecentTasksList', () => ({ RecentTasksList: () => <p>recent page</p> }));
vi.mock('../features/tasks/HistoryTasksList', () => ({
  HistoryTasksList: () => <p>history page</p>,
}));
vi.mock('../features/tasks/show/TaskShow', () => ({ TaskShow: () => <p>task page</p> }));
vi.mock('../features/appTokens/AppTokensPage', () => ({ AppTokensPage: () => <p>tokens page</p> }));
vi.mock('../features/overview/OverviewPage', () => ({
  OverviewPage: () => {
    if (overview.broken) {
      throw new Error('broken page');
    }
    return <p>overview page</p>;
  },
}));

const renderAt = (...initialEntries: string[]) => {
  const router = createAppRouter(createMemoryHistory({ initialEntries }));
  render(<App router={router} />);
  return router;
};

describe('app routes', () => {
  beforeEach(() => {
    checkAuth.mockClear();
    topBarRenders.mockClear();
    overview.broken = false;
  });

  it.each([
    ['/tasks', 'recent page'],
    ['/tasks/', 'recent page'],
    ['/history', 'history page'],
    ['/overview', 'overview page'],
    ['/task/abc-123', 'task page'],
    ['/app-tokens', 'tokens page'],
  ])('opens %s', async (path, page) => {
    renderAt(path);

    expect(await screen.findByText(page)).toBeInTheDocument();
    expect(screen.getByTestId('top-bar')).toBeInTheDocument();
  });

  // A redirect that added a history entry would bounce every Back straight forward again.
  it('replaces / with /tasks', async () => {
    const router = renderAt('/');

    expect(await screen.findByText('recent page')).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/tasks');
    expect(router.history).toHaveLength(1);
  });

  it('keeps the filters of a shared link as they were written', async () => {
    const router = renderAt('/tasks?status=in+progress&app=123');

    await screen.findByText('recent page');
    expect(router.state.location.searchStr).toBe('?status=in+progress&app=123');
  });

  it('says so when no page answers to the URL, and offers the way back', async () => {
    renderAt('/history', '/nowhere');

    expect(await screen.findByRole('heading', { name: 'Not found' })).toBeInTheDocument();
    expect(screen.getByTestId('top-bar')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Go back' }));
    expect(await screen.findByText('history page')).toBeInTheDocument();
  });

  it('opens Recent from a bad link with nothing behind it', async () => {
    renderAt('/nowhere');

    fireEvent.click(await screen.findByRole('button', { name: 'Go back' }));
    expect(await screen.findByText('recent page')).toBeInTheDocument();
  });

  it('keeps the top bar usable when a page throws, and recovers on the next one', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const consoleWarn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    overview.broken = true;
    const router = renderAt('/overview');

    expect(
      await screen.findByRole('heading', { name: 'Something went wrong' }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('top-bar')).toBeInTheDocument();

    await act(() => router.navigate({ to: '/history' }));
    expect(await screen.findByText('history page')).toBeInTheDocument();
    consoleError.mockRestore();
    consoleWarn.mockRestore();
  });

  it('checks the session on every page, without re-rendering the layout', async () => {
    const router = renderAt('/tasks');
    await screen.findByText('recent page');
    expect(checkAuth).toHaveBeenCalledTimes(1);
    const renders = topBarRenders.mock.calls.length;

    await act(() => router.navigate({ to: '/history' }));
    await screen.findByText('history page');

    await waitFor(() => expect(checkAuth).toHaveBeenCalledTimes(2));
    expect(topBarRenders).toHaveBeenCalledTimes(renders);
  });

  it.each([
    [
      '/history?app=null&startDate=soon&endDate=1700000000',
      'history page',
      { app: undefined, startDate: undefined, endDate: 1700000000 },
    ],
    ['/tasks?scope=theirs&search=%20x%20', 'recent page', { scope: undefined, search: 'x' }],
    ['/overview?pinned=', 'overview page', { pinned: '' }],
  ])('validates the parameters of %s', async (url, page, search) => {
    const router = renderAt(url);

    await screen.findByText(page);
    expect(router.state.matches.at(-1)?.search).toMatchObject(search);
  });
});
