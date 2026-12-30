import { ThemeProvider } from '@mui/material/styles';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { TestRouter } from '../../../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { resetServerConfigCache } from '../../../data/serverConfig';
import type { TaskStatus } from '../../../data/types';
import { darkTheme } from '../../../theme';
import { tokens } from '../../../theme/tokens';
import { TaskShow } from './TaskShow';

const mockUseTask = vi.fn();
const mockUseNotify = vi.fn();
const mockUsePermissions = vi.fn();
const mockUseIdentity = vi.fn();
const mockUseDeployLockState = vi.fn();
const mockUseOidcEnabled = vi.fn();
const mockHttpClient = vi.fn();
const mockGetAccessToken = vi.fn();
const mockUsePreviousDeploy = vi.fn();
let configResponse: Record<string, unknown>;

vi.mock('../../../shared/providers/NotificationProvider', () => ({ useNotify: () => mockUseNotify }));
vi.mock('../../../auth/useSession', () => ({
  usePermissions: () => mockUsePermissions(),
  useIdentity: () => mockUseIdentity(),
}));

// Both query hooks are stubbed rather than exercised here: each needs a
// QueryClient this suite deliberately does not stand up. Covered by
// useTask.test.tsx and usePreviousDeploy.test.tsx.
vi.mock('./useTask', () => ({
  useTask: (id: string | undefined) => mockUseTask(id),
}));

vi.mock('./usePreviousDeploy', () => ({
  usePreviousDeploy: () => mockUsePreviousDeploy(),
}));

vi.mock('../../deployLock/useDeployLockState', () => ({
  useDeployLockState: () => mockUseDeployLockState(),
}));

vi.mock('../../../shared/hooks/useOidcEnabled', () => ({
  useOidcEnabled: () => mockUseOidcEnabled(),
}));

vi.mock('../../../data/httpClient', () => ({
  httpClient: (...args: unknown[]) => mockHttpClient(...args),
}));

vi.mock('../../../auth/tokenStore', () => ({
  getAccessToken: () => mockGetAccessToken(),
  getTokenVersion: () => 1,
}));

const renderWithHistory = async (entries: string[], initialIndex?: number) => {
  const result = render(
    <TestRouter
      initialEntries={entries}
      initialIndex={initialIndex}
      pages={{
        '/task/$id': TaskShow,
        '/tasks': () => <div data-testid="tasks-route" />,
        '/history': () => <div data-testid="history-route" />,
      }}
    />,
  );
  await act(async () => {
    await Promise.resolve();
  });
  return result;
};

const renderWithRouter = async (path: string) => renderWithHistory([path]);

const buildTask = (overrides: Partial<TaskStatus> = {}): TaskStatus => ({
  id: 'task-1',
  app: 'demo-app',
  author: 'alice',
  project: 'demo',
  created: 1690000000,
  updated: 1690003600,
  status: 'deployed',
  status_reason: 'All good.',
  images: [{ image: 'registry/demo', tag: 'v1' }],
  ...overrides,
});

describe('TaskShow', () => {
  beforeEach(() => {
    mockUseTask.mockReset();
    mockUseNotify.mockClear();
    mockUsePermissions.mockReturnValue({
      groups: ['devops'], privilegedGroups: ['devops'],
      isPending: false,
    });
    mockUseIdentity.mockReturnValue({
      identity: { id: 'user-1', email: 'user@example.com' },
      isPending: false,
    });
    mockUseDeployLockState.mockReturnValue(false);
    mockUseOidcEnabled.mockReturnValue(true);
    mockHttpClient.mockReset();
    // The configuration is fetched once per page load and cached, so a case that sets
    // its own response would otherwise get the previous case's.
    resetServerConfigCache();
    configResponse = { oidc: { enabled: false } };
    mockHttpClient.mockImplementation((url: string) => {
      if (url === '/api/v1/config') {
        return Promise.resolve({ data: configResponse, status: 200, headers: {} as Headers });
      }
      return Promise.resolve({ data: {}, status: 202, headers: {} as Headers });
    });
    mockGetAccessToken.mockReturnValue('token');
    mockUsePreviousDeploy.mockReturnValue(null);
  });

  it('renders basic task summary when data resolves', async () => {
    const refetch = vi.fn();
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch,
    });

    await renderWithRouter('/task/task-1');

    // The app name is the title; the id is a copy chip, not a labelled field.
    expect(screen.getByRole('heading', { name: 'demo-app' })).toBeInTheDocument();
    expect(screen.queryByText(/^Task task-1/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /copy task id/i })).toHaveTextContent('task-1');
    expect(screen.getByText('Images')).toBeInTheDocument();
    expect(screen.getByText('Deployment')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Refresh/i })).toBeInTheDocument();
  });

  it('offers exactly one re-deploy action, not a separate retry', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'failed' }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getAllByRole('button', { name: /Deploy this version again/i })).toHaveLength(1);
    expect(screen.queryByRole('button', { name: /retry/i })).not.toBeInTheDocument();
  });

  it('leads with the failure reason and keeps the raw text reachable', async () => {
    const raw = 'Application deployment failed. Rollout status is not available\n\nSync operation phase: Failed';
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'failed', status_reason: raw }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByText('Why it failed')).toBeInTheDocument();
    expect(
      screen.getByText('Application deployment failed. Rollout status is not available'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Full reason from Argo CD/ }));
    // getByText collapses the newlines, so match the disclosed body by its tail.
    expect(screen.getByText(/Sync operation phase: Failed/)).toBeInTheDocument();
  });

  it('wraps a space-free raw reason instead of scrolling it sideways', async () => {
    // Argo CD embeds whole object specs as JSON with no spaces to break on.
    const raw = 'Sync operation message: {"Spec":{"Volumes":null,"InitContainers":null}}';
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'failed', status_reason: raw }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    fireEvent.click(screen.getByRole('button', { name: /Full reason from Argo CD/ }));
    const body = screen.getByText(/"InitContainers":null/, { selector: 'pre' });
    expect(body).toHaveStyle({ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' });
  });

  it('uses neutral wording for a reason that is not a failure', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'cancelled', status_reason: 'Cancelled by alice' }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByText('Status reason')).toBeInTheDocument();
    expect(screen.queryByText('Why it failed')).not.toBeInTheDocument();
  });

  it('omits the reason panel entirely when the task carries no reason', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask({ status_reason: '' }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.queryByText('Why it failed')).not.toBeInTheDocument();
    expect(screen.queryByText('Status reason')).not.toBeInTheDocument();
  });

  // Back and Refresh lead the page. Back is the only exit, including from a CI
  // deep link, where it falls back to the list rather than leaving the app.
  it('leads with Back and Refresh', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByRole('button', { name: 'Back' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();
  });

  it('links the previous deploy for the same app when there is one', async () => {
    mockUsePreviousDeploy.mockReturnValue({
      id: 'older-task-id',
      app: 'demo-app',
      author: 'alice',
      project: 'demo',
      created: 1689990000,
      updated: 1689990100,
      images: [],
    });
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByRole('link', { name: /older-ta/ })).toHaveAttribute(
      'href',
      '/task/older-task-id',
    );
  });

  it('says so plainly when no previous deploy was found', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByText('None found')).toBeInTheDocument();
  });

  describe('back navigation', () => {
    beforeEach(() => {
      mockUseTask.mockReturnValue({
        data: buildTask(),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });
    });

    it('returns to the previous in-app screen when one exists', async () => {
      await renderWithHistory(['/history', '/task/task-1'], 1);

      fireEvent.click(screen.getByRole('button', { name: /^Back$/ }));

      expect(await screen.findByTestId('history-route')).toBeInTheDocument();
    });

    it('goes to the task list when the detail page is the first history entry', async () => {
      await renderWithHistory(['/task/task-1']);

      fireEvent.click(screen.getByRole('button', { name: /^Back$/ }));

      expect(await screen.findByTestId('tasks-route')).toBeInTheDocument();
    });
  });

  describe('project field', () => {
    it('renders a plain project as text', async () => {
      mockUseTask.mockReturnValue({
        data: buildTask({ project: 'demo' }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');
      expect(screen.getByText('demo')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'demo' })).not.toBeInTheDocument();
    });

    it('links a URL project out to the repository', async () => {
      mockUseTask.mockReturnValue({
        data: buildTask({ project: 'https://project.example.com/' }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');

      const link = screen.getByRole('link', { name: 'project.example.com' });
      expect(link).toHaveAttribute('href', 'https://project.example.com/');
      expect(link).toHaveAttribute('target', '_blank');
    });

    it('falls back to an em-dash when the task has no project', async () => {
      mockUseTask.mockReturnValue({
        data: buildTask({ project: '' }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');

      expect(screen.getByText('Project').parentElement).toHaveTextContent('—');
      expect(screen.queryByRole('link', { name: /project/i })).not.toBeInTheDocument();
    });

    it('shortens a deep project url to host and final segment', async () => {
      const project = 'https://a-very-long-project-hostname.example.com/some/deep/path';
      mockUseTask.mockReturnValue({
        data: buildTask({ project }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');

      const link = screen.getByRole('link', {
        name: 'a-very-long-project-hostname.example.com/path',
      });
      expect(link).toHaveAttribute('href', project);
    });
  });

  describe('rollback details', () => {
    it('does not render the rollback field for a regular deployment', async () => {
      mockUseTask.mockReturnValue({
        data: buildTask({ is_rollback: false }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');
      expect(screen.queryByText(/Rollback of/i)).not.toBeInTheDocument();
    });

    it('links to the rollback target task when the id is present', async () => {
      mockUseTask.mockReturnValue({
        data: buildTask({ is_rollback: true, rollback_target_id: 'abcdef12-3456-4789-8abc-def012345678' }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');
      expect(screen.getByText(/Rollback of/i)).toBeInTheDocument();
      const link = screen.getByRole('link', { name: 'abcdef12' });
      expect(link).toHaveAttribute('href', '/task/abcdef12-3456-4789-8abc-def012345678');
    });

    it('shows fallback text when the rollback target id is missing', async () => {
      mockUseTask.mockReturnValue({
        data: buildTask({ is_rollback: true, rollback_target_id: '' }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');
      expect(screen.getByText('A previously deployed version')).toBeInTheDocument();
    });
  });

  it('shows loading indicator while fetching data', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: true,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');
    expect(screen.getByText(/Loading task details/i)).toBeInTheDocument();
  });

  it('renders not found message when API returns no data', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');
    expect(screen.getByText(/Task not found/i)).toBeInTheDocument();
  });

  it('notifies when task fetch fails', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: true,
      error: new Error('boom'),
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');
    expect(mockUseNotify).toHaveBeenCalledWith('Could not reach the Argo Watcher server', {
      type: 'error',
    });
  });

  // A 503 means the server refused to read, not that the task is gone. Claiming
  // "not found" for a deep link sends the reader hunting for a deleted task.
  it('names the read failure instead of claiming the task is missing', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: true,
      error: Object.assign(new Error('authentication provider unavailable'), {
        status: 503,
        body: { status: 'authentication provider unavailable', error: 'token validation failed' },
      }),
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByText('Argo Watcher cannot verify your session')).toBeInTheDocument();
    expect(screen.getByText(/could not reach the identity provider/i)).toBeInTheDocument();
    expect(screen.getByText(/OIDC issuer is reachable/)).toBeInTheDocument();
    expect(screen.queryByText(/Task not found/i)).not.toBeInTheDocument();
  });

  // The page polls every 10s while a task is in progress. Discarding a loaded task
  // over one failed poll is the blanking the task list deliberately avoids.
  it('keeps a loaded task on screen when a poll fails, and only toasts the cause', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: true,
      error: Object.assign(new Error('authentication provider unavailable'), {
        status: 503,
        body: { status: 'authentication provider unavailable', error: 'token validation failed' },
      }),
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByRole('heading', { name: 'demo-app' })).toBeInTheDocument();
    expect(screen.queryByText('Argo Watcher cannot verify your session')).not.toBeInTheDocument();
    expect(mockUseNotify).toHaveBeenCalledWith('Argo Watcher cannot verify your session', {
      type: 'error',
    });
  });

  // fetchTask throws with the response's own status, so a body reporting an
  // error on a 2xx reaches here as 200 and must show the server's text, not "not found".
  it('shows the server text when a successful response reports an error', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: true,
      error: Object.assign(new Error('task not found'), {
        status: 200,
        body: { id: 'task-1', error: 'task not found' },
      }),
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByText('The Argo Watcher server reported an error')).toBeInTheDocument();
    expect(screen.queryByText(/could not be located/i)).not.toBeInTheDocument();
  });

  // react-query keeps the loaded task, so nothing on screen changes — without the toast
  // the reader would go on trusting a task that has since disappeared.
  it('toasts when a loaded task starts returning 404 on refresh', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: true,
      error: Object.assign(new Error('task not found'), {
        status: 404,
        body: { id: 'task-1', error: 'task not found' },
      }),
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByRole('heading', { name: 'demo-app' })).toBeInTheDocument();
    expect(mockUseNotify).toHaveBeenCalledWith('This task is no longer available', {
      type: 'error',
    });
  });

  it('still reports a genuinely missing task as not found, without an error toast', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: true,
      error: Object.assign(new Error('task not found'), {
        status: 404,
        body: { id: 'task-1', error: 'task not found' },
      }),
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByText(/Task not found/i)).toBeInTheDocument();
    // The card already says it; a toast repeating it would be noise.
    expect(mockUseNotify).not.toHaveBeenCalledWith(expect.anything(), { type: 'error' });
  });

  it('warns when the configuration answers 200 with no body', async () => {
    // A proxy interstitial in front of the API. It used to disable the Argo CD button
    // silently, which reads as "no Argo CD URL configured" rather than a failure.
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });
    mockHttpClient.mockImplementation((url: string) => {
      if (url === '/api/v1/config') {
        return Promise.resolve({ data: undefined, status: 200, headers: {} as Headers });
      }
      return Promise.resolve({ data: {}, status: 202, headers: {} as Headers });
    });

    await renderWithRouter('/task/task-1');

    await waitFor(() =>
      expect(mockUseNotify).toHaveBeenCalledWith(expect.any(String), { type: 'warning' }),
    );
  });

  it('warns when configuration request fails', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });
    mockHttpClient.mockRejectedValueOnce(new Error('cfg fail'));

    await renderWithRouter('/task/task-1');

    await waitFor(() => expect(mockUseNotify).toHaveBeenCalledWith('cfg fail', { type: 'warning' }));
  });

  it('invokes refetch when Refresh button clicked', async () => {
    const refetch = vi.fn();
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch,
    });

    await renderWithRouter('/task/task-1');
    fireEvent.click(screen.getByRole('button', { name: /Refresh/i }));

    expect(refetch).toHaveBeenCalled();
  });

  it('shows fallback when identifier missing', async () => {
    mockUseTask.mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    render(
      <TestRouter initialEntries={['/task']}>
        <TaskShow />
      </TestRouter>,
    );

    await act(async () => {
      await Promise.resolve();
    });

    expect(screen.getByText(/Task not specified/i)).toBeInTheDocument();
  });

  it('keeps the elapsed time moving while polls return unchanged data', async () => {
    vi.useFakeTimers();
    try {
      const created = Math.floor(Date.now() / 1000) - 50;
      mockUseTask.mockReturnValue({
        data: buildTask({ status: 'in progress', created, updated: created }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');
      expect(screen.getByText(/running for 50s/)).toBeInTheDocument();

      act(() => {
        vi.advanceTimersByTime(75_000);
      });
      expect(screen.getByText(/running for 2m 05s/)).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps the relative times moving on a finished task', async () => {
    vi.useFakeTimers();
    try {
      const now = Math.floor(Date.now() / 1000);
      mockUseTask.mockReturnValue({
        data: buildTask({ status: 'deployed', created: now - 240, updated: now - 180 }),
        isLoading: false,
        isError: false,
        refetch: vi.fn(),
      });

      await renderWithRouter('/task/task-1');
      expect(screen.getByText(/· 4 minutes ago/)).toBeInTheDocument();
      expect(screen.getByText(/· 3 minutes ago/)).toBeInTheDocument();

      act(() => {
        vi.advanceTimersByTime(60_000);
      });
      expect(screen.getByText(/· 5 minutes ago/)).toBeInTheDocument();
      expect(screen.getByText(/· 4 minutes ago/)).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('triggers rollback request when confirmed', async () => {
    const refetch = vi.fn();
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'deployed' }),
      isLoading: false,
      isError: false,
      refetch,
    });

    await renderWithRouter('/task/task-1');

    fireEvent.click(screen.getByRole('button', { name: /Deploy this version again/i }));
    fireEvent.click(screen.getByRole('button', { name: /^Roll back$/ }));

    await waitFor(() => {
      expect(mockHttpClient).toHaveBeenCalledWith('/api/v1/tasks', expect.any(Object));
    });

    const postCall = mockHttpClient.mock.calls.find(([url]) => url === '/api/v1/tasks');
    expect(postCall).toBeDefined();
    const [, options] = postCall as [string, Record<string, unknown>];
    expect(options).toMatchObject({
      method: 'POST',
    });
    expect((options as { body: Record<string, unknown> }).body).toMatchObject({
      author: 'user@example.com',
    });
    // httpClient attaches the session token itself (httpClient.test.ts).
    expect((options as { headers?: Record<string, string> }).headers).toBeUndefined();
  });

  it.each([
    { name: 'a timeout above the default', stored: 3600, serverDefault: 900, sent: 3600 },
    { name: 'no timeout when the default has been raised since', stored: 300, serverDefault: 900, sent: undefined },
    { name: 'the timeout when the default is unknown', stored: 300, serverDefault: undefined, sent: 300 },
  ])('redeploys with $name, and the refresh override', async ({ stored, serverDefault, sent }) => {
    configResponse = { oidc: { enabled: false }, deployment_timeout: serverDefault };
    mockUseTask.mockReturnValue({
      data: { ...buildTask({ status: 'deployed' }), timeout: stored, refresh: false },
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');
    fireEvent.click(screen.getByRole('button', { name: /Deploy this version again/i }));
    fireEvent.click(screen.getByRole('button', { name: /^Roll back$/ }));

    await waitFor(() => expect(mockHttpClient).toHaveBeenCalledWith('/api/v1/tasks', expect.any(Object)));
    const [, options] = mockHttpClient.mock.calls.find(([url]) => url === '/api/v1/tasks') as [
      string,
      { body: Record<string, unknown> },
    ];
    expect(options.body.refresh).toBe(false);
    expect(options.body.timeout).toBe(sent);
  });

  it('disables rollback button when deploy lock active', async () => {
    mockUseDeployLockState.mockReturnValue(true);
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'deployed' }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    expect(screen.getByRole('button', { name: /Deploy this version again/i })).toBeDisabled();
  });

  it('disables Argo CD button when config lacks application URL', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    const button = await screen.findByRole('button', { name: /^Argo CD$/ });
    expect(button).toBeDisabled();
  });

  it('enables Argo CD link when alias is configured', async () => {
    configResponse = { oidc: { enabled: false }, argo_cd_url_alias: 'https://argocd.example' };
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    const link = await screen.findByRole('link', { name: /^Argo CD$/ });
    expect(link).toHaveAttribute('href', 'https://argocd.example/applications/demo-app');
  });

  it('keeps the application route in the path of a URL carrying a query', async () => {
    configResponse = { oidc: { enabled: false }, argo_cd_url: 'https://argocd.local/platform?view=tree#overview' };
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    const link = await screen.findByRole('link', { name: /^Argo CD$/ });
    expect(link).toHaveAttribute(
      'href',
      'https://argocd.local/platform/applications/demo-app?view=tree#overview',
    );
  });

  it('prefers the alias over the server URL', async () => {
    // The alias exists for an ARGO_URL the browser cannot reach.
    configResponse = {
      oidc: { enabled: false },
      argo_cd_url_alias: 'https://argocd.example',
      argo_cd_url: 'https://argocd.local/platform',
    };
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    const link = await screen.findByRole('link', { name: /^Argo CD$/ });
    expect(link).toHaveAttribute('href', 'https://argocd.example/applications/demo-app');
  });

  it('builds Argo CD link from the server URL', async () => {
    configResponse = { oidc: { enabled: false }, argo_cd_url: 'https://argocd.local/platform/' };
    mockUseTask.mockReturnValue({
      data: buildTask(),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });

    await renderWithRouter('/task/task-1');

    const link = await screen.findByRole('link', { name: /^Argo CD$/ });
    expect(link).toHaveAttribute('href', 'https://argocd.local/platform/applications/demo-app');
  });

  it('shows a failed task in the dark palette in dark mode', async () => {
    mockUseTask.mockReturnValue({
      data: buildTask({ status: 'failed', status_reason: 'Rollout failed' }),
      isLoading: false,
      isError: false,
      refetch: vi.fn(),
    });
    render(
      <ThemeProvider theme={darkTheme}>
        <TestRouter initialEntries={['/task/task-1']} pages={{ '/task/$id': TaskShow }} />
      </ThemeProvider>,
    );

    expect(await screen.findByText('Why it failed')).toBeInTheDocument();
    const panelHeader = screen.getByText('Why it failed').parentElement!;
    expect(within(panelHeader).getByTestId('status-lamp')).toHaveStyle({
      backgroundColor: tokens.statusFailedFgDark,
    });
    expect(screen.getByText('v1')).toHaveStyle({ backgroundColor: tokens.surface2Dark });
  });
});
