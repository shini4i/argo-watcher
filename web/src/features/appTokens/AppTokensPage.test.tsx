import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { redirectsReleased } from '../../auth/redirectHold';
import { AppTokensPage } from './AppTokensPage';
import type { AppToken } from './appTokensService';
import { TimezoneProvider } from '../../shared/providers/TimezoneProvider';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';

vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);

const notifyMock = vi.fn();
const availableMock = vi.fn();
const permissionsMock = vi.fn();
const listMock = vi.fn();
const issueMock = vi.fn();
const revokeMock = vi.fn();

vi.mock('./appTokensService', async () => {
  const actual = await vi.importActual<typeof import('./appTokensService')>('./appTokensService');
  return {
    ...actual,
    listAppTokens: () => listMock(),
    issueAppToken: (request: unknown) => issueMock(request),
    revokeAppToken: (id: string) => revokeMock(id),
  };
});

vi.mock('../../shared/hooks/useAppTokensAvailable', () => ({
  useAppTokensAvailable: () => availableMock(),
}));

vi.mock('../../auth/useSession', () => ({ usePermissions: () => permissionsMock() }));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => notifyMock }));

const token = (overrides: Partial<AppToken> = {}): AppToken => ({
  id: 'a1',
  all_apps: false,
  apps: ['app1'],
  hint: '3f9a',
  description: 'ci pipeline',
  created_by: 'alice',
  created_at: 1_700_000_000_000,
  ...overrides,
});

const privileged = () => ({ groups: ['admins'], privilegedGroups: ['admins'], isPending: false });

describe('AppTokensPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    availableMock.mockReturnValue(true);
    permissionsMock.mockReturnValue(privileged());
    listMock.mockResolvedValue([]);
  });

  describe('access', () => {
    it.each([
      ['an unprivileged user', true, { groups: ['devs'], privilegedGroups: ['admins'], isPending: false }],
      ['a server without the feature', false, privileged()],
      ['an unresolved availability', null, privileged()],
    ])('refuses %s', async (_name, oidc, permissions) => {
      availableMock.mockReturnValue(oidc);
      permissionsMock.mockReturnValue(permissions);

      render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

      expect(
        await screen.findByText(/require authentication, the Postgres state backend, and privileged/i),
      ).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Issue token' })).not.toBeInTheDocument();
    });
  });

  it('lists the issued tokens without ever showing a secret', async () => {
    listMock.mockResolvedValue([
      token(),
      token({ id: 'a2', all_apps: true, apps: [], hint: 'bb01', description: '' }),
      token({ id: 'a3', hint: 'cc02', revoked_at: 1_700_000_100_000 }),
    ]);

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    expect(await screen.findByText('awt_…3f9a')).toBeInTheDocument();
    expect(screen.getByText('All applications')).toBeInTheDocument();
    expect(screen.getAllByText('app1')).toHaveLength(2);
    expect(screen.getByText('Revoked')).toBeInTheDocument();
    expect(screen.getAllByText('Active')).toHaveLength(2);

    // A revoked token cannot be revoked again, so it carries no action.
    expect(screen.getAllByRole('button', { name: 'Revoke' })).toHaveLength(2);
  });

  it.each([
    ['utc', ['14 Nov 2023, 22:13:20', '15 Nov 2023, 22:13:20', '16 Nov 2023, 22:13:20']],
    ['local', ['15 Nov 2023, 07:13:20', '16 Nov 2023, 07:13:20', '17 Nov 2023, 07:13:20']],
  ])('shows times in the %s timezone the user picked', async (mode, [created, lastUsed, expires]) => {
    vi.stubEnv('TZ', 'Asia/Tokyo');
    localStorage.setItem('argo-watcher:timezone', mode);
    try {
      listMock.mockResolvedValue([
        token({ last_used_at: 1_700_086_400_000, expires_at: 1_700_172_800_000 }),
      ]);
      const { wrapper: Wrapper } = createQueryClientWrapper();

      render(
        <TimezoneProvider>
          <AppTokensPage />
        </TimezoneProvider>,
        { wrapper: Wrapper },
      );

      expect(await screen.findByText(created)).toBeInTheDocument();
      expect(screen.getByText(lastUsed)).toBeInTheDocument();
      expect(screen.getByText(expires)).toBeInTheDocument();
    } finally {
      localStorage.removeItem('argo-watcher:timezone');
      vi.unstubAllEnvs();
    }
  });

  it('marks a token expired once its expiry passes while the page is open', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      listMock.mockResolvedValue([token({ expires_at: Date.now() + 2_000 })]);

      render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });
      expect(await screen.findByText('Active')).toBeInTheDocument();

      act(() => {
        vi.advanceTimersByTime(3_000);
      });

      expect(screen.getByText('Expired')).toBeInTheDocument();
      expect(screen.queryByText('Active')).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('says so when nothing has been issued', async () => {
    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    expect(await screen.findByText(/No deploy tokens have been issued/i)).toBeInTheDocument();
  });

  it('surfaces a failure to load', async () => {
    listMock.mockRejectedValue(new Error('unauthorized'));

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    expect(await screen.findByText('unauthorized')).toBeInTheDocument();
  });

  it('shows a freshly issued secret once, then forgets it', async () => {
    const user = userEvent.setup();
    issueMock.mockResolvedValue(token({ secret: 'awt_brandNewSecret' }));

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    await user.click(await screen.findByRole('button', { name: 'Issue token' }));
    await user.type(screen.getByLabelText(/^Applications/), 'app1');
    await user.click(screen.getByRole('button', { name: 'Issue' }));

    const secretField = await screen.findByLabelText('Deploy token secret');
    expect(secretField).toHaveValue('awt_brandNewSecret');
    expect(issueMock).toHaveBeenCalledWith(
      expect.objectContaining({ apps: ['app1'] }),
    );

    await user.click(screen.getByRole('button', { name: 'Done' }));

    await waitFor(() => {
      expect(screen.queryByLabelText('Deploy token secret')).not.toBeInTheDocument();
    });
  });

  // A redirect to sign in would destroy a secret nobody has copied yet.
  it('holds redirects from issuing a token until its secret is dismissed', async () => {
    const user = userEvent.setup();
    let answer: (created: AppToken) => void = () => undefined;
    issueMock.mockReturnValue(
      new Promise<AppToken>(resolve => {
        answer = resolve;
      }),
    );
    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });
    await user.click(await screen.findByRole('button', { name: 'Issue token' }));
    await user.type(screen.getByLabelText(/^Applications/), 'app1');
    await user.click(screen.getByRole('button', { name: 'Issue' }));

    const released = vi.fn();
    void redirectsReleased().then(released);
    await act(async () => answer(token({ secret: 'awt_brandNewSecret' })));
    await screen.findByLabelText('Deploy token secret');
    expect(released).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(released).toHaveBeenCalled());
  });

  it('keeps an open secret on screen when the user loses access', async () => {
    const user = userEvent.setup();
    issueMock.mockResolvedValue(token({ secret: 'awt_brandNewSecret' }));
    const { rerender } = render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });
    await user.click(await screen.findByRole('button', { name: 'Issue token' }));
    await user.type(screen.getByLabelText(/^Applications/), 'app1');
    await user.click(screen.getByRole('button', { name: 'Issue' }));
    await screen.findByLabelText('Deploy token secret');

    permissionsMock.mockReturnValue({ groups: [], privilegedGroups: ['admins'], isPending: false });
    rerender(<AppTokensPage />);

    expect(screen.getByLabelText('Deploy token secret')).toHaveValue('awt_brandNewSecret');
    await user.click(screen.getByRole('button', { name: 'Done' }));
    const released = vi.fn();
    void redirectsReleased().then(released);
    await waitFor(() => expect(released).toHaveBeenCalled());
  });

  it('releases redirects when issuing fails', async () => {
    const user = userEvent.setup();
    issueMock.mockRejectedValue(new Error('refused'));
    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });
    await user.click(await screen.findByRole('button', { name: 'Issue token' }));
    await user.type(screen.getByLabelText(/^Applications/), 'app1');
    await user.click(screen.getByRole('button', { name: 'Issue' }));
    await screen.findByText('refused');

    const released = vi.fn();
    void redirectsReleased().then(released);
    await waitFor(() => expect(released).toHaveBeenCalled());
  });

  it('revokes a token and reloads the list', async () => {
    const user = userEvent.setup();
    listMock.mockResolvedValue([token()]);
    revokeMock.mockResolvedValue(undefined);

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    await user.click(await screen.findByRole('button', { name: 'Revoke' }));

    await waitFor(() => {
      expect(revokeMock).toHaveBeenCalledWith('a1');
    });
    // Two loads: the initial one and the reload after the mutation, so the table
    // shows what the server holds rather than an optimistic guess.
    await waitFor(() => expect(listMock).toHaveBeenCalledTimes(2));
  });

  // The secret is shown once; a failed reload must not swallow it.
  it('still shows the new secret when the reload after issuing fails', async () => {
    const user = userEvent.setup();
    listMock.mockResolvedValueOnce([token()]).mockRejectedValue(new Error('reload failed'));
    issueMock.mockResolvedValue(token({ id: 'a2', hint: '9b1c', secret: 'awt_brandNewSecret' }));

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    await user.click(await screen.findByRole('button', { name: 'Issue token' }));
    await user.type(screen.getByLabelText(/^Applications/), 'app1');
    await user.click(screen.getByRole('button', { name: 'Issue' }));

    expect(await screen.findByLabelText('Deploy token secret')).toHaveValue('awt_brandNewSecret');
    expect(await screen.findByText('reload failed')).toBeInTheDocument();
    expect(screen.getByText('awt_…3f9a')).toBeInTheDocument();
  });

  it('keeps the row and reports no revoke failure when only the reload fails', async () => {
    const user = userEvent.setup();
    listMock.mockResolvedValueOnce([token()]).mockRejectedValue(new Error('reload failed'));
    revokeMock.mockResolvedValue(undefined);

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    await user.click(await screen.findByRole('button', { name: 'Revoke' }));

    expect(await screen.findByText('reload failed')).toBeInTheDocument();
    expect(screen.getByText('awt_…3f9a')).toBeInTheDocument();
    await waitFor(() => expect(notifyMock).toHaveBeenCalledWith('Deploy token revoked.', { type: 'info' }));
    expect(notifyMock).not.toHaveBeenCalledWith(expect.anything(), { type: 'error' });
  });

  it('reports a failed revocation without dropping the row', async () => {
    const user = userEvent.setup();
    listMock.mockResolvedValue([token()]);
    revokeMock.mockRejectedValue(new Error('token is gone'));

    render(<AppTokensPage />, { wrapper: createQueryClientWrapper().wrapper });

    await user.click(await screen.findByRole('button', { name: 'Revoke' }));

    await waitFor(() => {
      expect(notifyMock).toHaveBeenCalledWith('token is gone', { type: 'error' });
    });
    expect(screen.getByText('awt_…3f9a')).toBeInTheDocument();
  });
});
