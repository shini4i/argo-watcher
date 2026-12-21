import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestRouter, routerReady } from '../../test/TestRouter';

const navigateMock = vi.fn();
vi.mock('@tanstack/react-router', async importOriginal => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateMock,
}));
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { HttpResponse } from '../../data/httpClient';
import { ThemeModeProvider, useThemeMode } from '../../theme/ThemeModeProvider';
import { ConfigDrawer } from './ConfigDrawer';
import { deployLockService } from '../../features/deployLock/deployLockService';
import { DeployLockProvider } from '../../features/deployLock/DeployLockProvider';
import { TimezoneProvider } from '../../shared/providers/TimezoneProvider';
import { getRepoCacheUsage, purgeRepoCache } from '../../features/repoCache/repoCacheService';

vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);

const notifyMock = vi.fn();
const oidcEnabledMock = vi.fn();
const appTokensAvailableMock = vi.fn();
const permissionsMock = vi.fn();
const identityMock = vi.fn();

vi.mock('../../features/deployLock/deployLockService', () => ({
  deployLockService: {
    setLock: vi.fn(),
    releaseLock: vi.fn(),
    subscribe: vi.fn(),
  },
}));

vi.mock('../../features/repoCache/repoCacheService', () => ({
  purgeRepoCache: vi.fn(),
  // Never settles unless a test resolves it, so drawers outside the cache tests stay quiet.
  getRepoCacheUsage: vi.fn(() => new Promise(() => undefined)),
}));

vi.mock('../../shared/hooks/useOidcEnabled', () => ({
  useOidcEnabled: () => oidcEnabledMock(),
}));

vi.mock('../../shared/hooks/useAppTokensAvailable', () => ({
  useAppTokensAvailable: () => appTokensAvailableMock(),
}));

vi.mock('../../auth/useSession', () => ({
  usePermissions: () => permissionsMock(),
  useIdentity: () => identityMock(),
}));
vi.mock('../../auth/useSignOut', () => ({ useSignOut: () => vi.fn() }));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => notifyMock }));

const ThemeModeConsumer = () => {
  const { mode } = useThemeMode();
  return <span data-testid="theme-mode">{mode}</span>;
};

const renderDrawer = async () => {
  const view = render(
    <TestRouter>
    <ThemeModeProvider>
      <TimezoneProvider>
        <DeployLockProvider>
          <ThemeModeConsumer />
          <ConfigDrawer open onClose={() => undefined} version="1.0.0" />
        </DeployLockProvider>
      </TimezoneProvider>
    </ThemeModeProvider>
    </TestRouter>,
  );
  await routerReady();
  return view;
};

describe('ConfigDrawer', () => {
  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    notifyMock.mockReset();
    vi.mocked(deployLockService.setLock).mockReset();
    vi.mocked(deployLockService.releaseLock).mockReset();
    vi.mocked(deployLockService.subscribe).mockReset();
    oidcEnabledMock.mockReset();
    permissionsMock.mockReset();
    identityMock.mockReset();
    identityMock.mockReturnValue({
      identity: { id: 'user-id', fullName: 'Shini4i' },
      isPending: false,
    });
    oidcEnabledMock.mockReturnValue(true);
    appTokensAvailableMock.mockReturnValue(true);
    permissionsMock.mockReturnValue({
      groups: ['devops'], privilegedGroups: ['devops'],
      isPending: false,
    });
    vi.mocked(deployLockService.subscribe).mockImplementation(listener => {
      listener(false);
      return () => undefined;
    });
    vi.mocked(deployLockService.setLock).mockResolvedValue({
      data: {},
      status: 200,
      headers: {} as HttpResponse<unknown>['headers'],
    });
    vi.mocked(deployLockService.releaseLock).mockResolvedValue({
      data: {},
      status: 200,
      headers: {} as HttpResponse<unknown>['headers'],
    });
  });

  it('toggles theme mode', async () => {
    await renderDrawer();
    const user = userEvent.setup();
    const toggleButton = await screen.findByRole('button', { name: /Switch to dark/i });
    await user.click(toggleButton);
    expect(screen.getByTestId('theme-mode').textContent).toBe('dark');
  });

  it('disables deploy lock switch when user not privileged', async () => {
    permissionsMock.mockReturnValue({
      groups: ['dev'], privilegedGroups: ['admins'],
      isPending: false,
    });
    await renderDrawer();

    await screen.findByRole('switch', { name: /toggle deploy lock/i });
    const toggles = screen.getAllByRole('switch', { name: /toggle deploy lock/i });
    expect(toggles).toHaveLength(1);
    expect(toggles[0]).toBeDisabled();
  });

  it('hides the deploy lock toggle when OIDC is disabled', async () => {
    oidcEnabledMock.mockReturnValue(false);
    await renderDrawer();

    expect(screen.queryByRole('switch', { name: /toggle deploy lock/i })).toBeNull();
    expect(screen.getByText(/manual deploy lock requires authentication/i)).toBeInTheDocument();
  });

  it('hides the deploy lock toggle while OIDC status is unknown', async () => {
    oidcEnabledMock.mockReturnValue(null);
    await renderDrawer();

    expect(screen.queryByRole('switch', { name: /toggle deploy lock/i })).toBeNull();
    expect(screen.getByText(/checking permissions/i)).toBeInTheDocument();
  });

  it('calls deploy lock service when toggled', async () => {
    await renderDrawer();
    await screen.findByRole('switch', { name: /toggle deploy lock/i });

    const user = userEvent.setup();
    await user.click(screen.getByRole('switch', { name: /toggle deploy lock/i }));
    expect(deployLockService.setLock).toHaveBeenCalled();
  });

  it('updates timezone preference when toggled', async () => {
    await renderDrawer();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: /Local/ }));

    expect(globalThis.localStorage?.getItem('argo-watcher:timezone')).toBe('local');
  });

  it('releases deploy lock when already engaged', async () => {
    vi.mocked(deployLockService.subscribe).mockImplementation(listener => {
      listener(true);
      return () => undefined;
    });
    await renderDrawer();
    const user = userEvent.setup();
    await user.click(await screen.findByRole('switch', { name: /toggle deploy lock/i }));

    expect(deployLockService.releaseLock).toHaveBeenCalled();
    expect(notifyMock).toHaveBeenCalledWith('Deploy lock released.', { type: 'info' });
  });

  it('shows the signed-in user badge with a crown for privileged users', async () => {
    await renderDrawer();

    expect(screen.getByText('Shini4i')).toBeInTheDocument();
    expect(screen.getByRole('img', { name: /privileged access/i })).toBeInTheDocument();
  });

  it('drops the crown for a user outside the privileged groups', async () => {
    permissionsMock.mockReturnValue({
      groups: ['dev'], privilegedGroups: ['devops'],
      isPending: false,
    });
    await renderDrawer();

    expect(screen.getByText('Shini4i')).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: /privileged access/i })).toBeNull();
  });

  it('hides the user badge when OIDC is disabled', async () => {
    oidcEnabledMock.mockReturnValue(false);
    await renderDrawer();

    expect(screen.queryByText('Shini4i')).toBeNull();
    expect(screen.queryByRole('img', { name: /privileged access/i })).toBeNull();
  });

  it('hides the user badge while the OIDC status is unknown', async () => {
    oidcEnabledMock.mockReturnValue(null);
    await renderDrawer();

    expect(screen.queryByText('Shini4i')).toBeNull();
    expect(screen.queryByRole('img', { name: /privileged access/i })).toBeNull();
  });

  it('does not render the backend configuration section', async () => {
    await renderDrawer();
    expect(screen.queryByText(/Backend Configuration/i)).toBeNull();
    expect(screen.queryByRole('button', { name: /copy configuration/i })).toBeNull();
  });
});

describe('ConfigDrawer deploy tokens section', () => {
  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    vi.clearAllMocks();
    (deployLockService.subscribe as ReturnType<typeof vi.fn>).mockReturnValue(() => undefined);
    identityMock.mockReturnValue({ identity: { id: 'user-id' }, isPending: false });
    oidcEnabledMock.mockReturnValue(true);
    notifyMock.mockReset();
  });

  const privileged = { groups: ['devops'], privilegedGroups: ['devops'], isPending: false };

  it('offers the section to a privileged user on a server that has the feature', async () => {
    appTokensAvailableMock.mockReturnValue(true);
    permissionsMock.mockReturnValue(privileged);

    await renderDrawer();

    expect(await screen.findByText('Deploy tokens')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Manage' })).toBeInTheDocument();
  });

  it.each([
    ['the feature is unavailable', false, privileged],
    ['availability is still unknown', null, privileged],
    [
      'the user is not privileged',
      true,
      { groups: ['devs'], privilegedGroups: ['devops'], isPending: false },
    ],
  ])('hides the section when %s', async (_name, available, permissions) => {
    // The endpoints fall through to the HTML catch-all when the server lacks them,
    // which answers 200 — so an ungated entry point would lead to a page claiming
    // no tokens exist rather than failing.
    appTokensAvailableMock.mockReturnValue(available);
    permissionsMock.mockReturnValue(permissions);

    await renderDrawer();

    expect(await screen.findByText('Workspace controls')).toBeInTheDocument();
    expect(screen.queryByText('Deploy tokens')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Manage' })).not.toBeInTheDocument();
  });
});

// The '/app-tokens' path is written in both ConfigDrawer and App.tsx's route table.
// App.test.tsx pins the route list and this pins the button, so a typo in either
// can no longer leave both suites green with a dead entry point.
describe('ConfigDrawer Manage navigation', () => {
  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    vi.clearAllMocks();
    (deployLockService.subscribe as ReturnType<typeof vi.fn>).mockReturnValue(() => undefined);
    identityMock.mockReturnValue({ identity: { id: 'user-id' }, isPending: false });
    oidcEnabledMock.mockReturnValue(true);
    appTokensAvailableMock.mockReturnValue(true);
    permissionsMock.mockReturnValue({
      groups: ['devops'], privilegedGroups: ['devops'],
      isPending: false,
    });
  });

  it('navigates to the token page and closes the drawer', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(
      <TestRouter>
        <ThemeModeProvider>
          <TimezoneProvider>
            <DeployLockProvider>
              <ConfigDrawer open onClose={onClose} version="1.0.0" />
            </DeployLockProvider>
          </TimezoneProvider>
        </ThemeModeProvider>
      </TestRouter>,
    );
    await routerReady();

    await user.click(await screen.findByRole('button', { name: 'Manage' }));

    expect(navigateMock).toHaveBeenCalledWith({ to: '/app-tokens' });
    expect(onClose).toHaveBeenCalled();
  });
});

describe('ConfigDrawer repository cache section', () => {
  const privileged = { groups: ['devops'], privilegedGroups: ['devops'], isPending: false };

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    vi.clearAllMocks();
    (deployLockService.subscribe as ReturnType<typeof vi.fn>).mockReturnValue(() => undefined);
    identityMock.mockReturnValue({ identity: { id: 'user-id' }, isPending: false });
    oidcEnabledMock.mockReturnValue(true);
    appTokensAvailableMock.mockReturnValue(false);
    permissionsMock.mockReturnValue(privileged);
    vi.mocked(getRepoCacheUsage).mockResolvedValue({
      total_bytes: 1024 ** 3,
      used_bytes: 0,
      available_bytes: 1024 ** 3,
      repos: 1,
    });
  });

  it('shows the volume usage and reads it again after a purge', async () => {
    vi.mocked(purgeRepoCache).mockResolvedValue(1);
    const user = userEvent.setup();
    await renderDrawer();

    expect(await screen.findByRole('progressbar', { name: 'Repository cache volume usage' })).toBeInTheDocument();
    expect(getRepoCacheUsage).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: 'Purge' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    await waitFor(() => expect(getRepoCacheUsage).toHaveBeenCalledTimes(2));
  });

  it('reads the usage again after a refused purge', async () => {
    vi.mocked(purgeRepoCache).mockRejectedValue(new Error('purge refused: deployments are in progress'));
    const user = userEvent.setup();
    await renderDrawer();

    await screen.findByRole('progressbar', { name: 'Repository cache volume usage' });
    await user.click(screen.getByRole('button', { name: 'Purge' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    await waitFor(() => expect(getRepoCacheUsage).toHaveBeenCalledTimes(2));
  });

  it('purges the cache after the user confirms', async () => {
    vi.mocked(purgeRepoCache).mockResolvedValue(2);
    const user = userEvent.setup();
    await renderDrawer();

    await user.click(await screen.findByRole('button', { name: 'Purge' }));
    expect(purgeRepoCache).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    expect(purgeRepoCache).toHaveBeenCalledTimes(1);
    expect(notifyMock).toHaveBeenCalledWith('Repository cache purged: 2 cached repositories removed.', {
      type: 'info',
    });
  });

  it('disables the dialog while the purge runs and closes it afterwards', async () => {
    let resolvePurge: (removed: number) => void = () => undefined;
    vi.mocked(purgeRepoCache).mockReturnValue(new Promise(resolve => { resolvePurge = resolve; }));
    const user = userEvent.setup();
    await renderDrawer();

    await user.click(await screen.findByRole('button', { name: 'Purge' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    expect(screen.getByRole('button', { name: 'Purge cache' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    expect(purgeRepoCache).toHaveBeenCalledTimes(1);

    resolvePurge(1);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Purge repository cache?' })).toBeNull());
  });

  it('closes the dialog when the purge is refused', async () => {
    vi.mocked(purgeRepoCache).mockRejectedValue(new Error('deployments are in progress'));
    const user = userEvent.setup();
    await renderDrawer();

    await user.click(await screen.findByRole('button', { name: 'Purge' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Purge repository cache?' })).toBeNull());
  });

  it('does nothing when the user dismisses the dialog with Escape', async () => {
    const user = userEvent.setup();
    await renderDrawer();

    await user.click(await screen.findByRole('button', { name: 'Purge' }));
    await user.keyboard('{Escape}');

    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Purge repository cache?' })).toBeNull(),
    );
    expect(purgeRepoCache).not.toHaveBeenCalled();
  });

  it('does nothing when the user cancels', async () => {
    const user = userEvent.setup();
    await renderDrawer();

    await user.click(await screen.findByRole('button', { name: 'Purge' }));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));

    expect(purgeRepoCache).not.toHaveBeenCalled();
  });

  it('shows the reason the server refused the purge', async () => {
    vi.mocked(purgeRepoCache).mockRejectedValue(new Error('deployments are in progress'));
    const user = userEvent.setup();
    await renderDrawer();

    await user.click(await screen.findByRole('button', { name: 'Purge' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    expect(notifyMock).toHaveBeenCalledWith('deployments are in progress', { type: 'error' });
  });

  it.each([
    ['OIDC is disabled', false, privileged],
    ['the OIDC status is unknown', null, privileged],
    ['the user is not privileged', true, { groups: ['devs'], privilegedGroups: ['devops'], isPending: false }],
  ])('hides the section when %s', async (_name, oidcEnabled, permissions) => {
    oidcEnabledMock.mockReturnValue(oidcEnabled);
    permissionsMock.mockReturnValue(permissions);
    await renderDrawer();

    expect(await screen.findByText('Workspace controls')).toBeInTheDocument();
    expect(screen.queryByText('Repository cache')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Purge' })).not.toBeInTheDocument();
    expect(getRepoCacheUsage).not.toHaveBeenCalled();
  });
});
