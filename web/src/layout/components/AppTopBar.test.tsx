import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestRouter, routerReady } from '../../test/TestRouter';
import { describe, expect, it, vi, beforeEach } from 'vitest';
import type { HttpResponse } from '../../data/httpClient';
import { ThemeModeProvider } from '../../theme/ThemeModeProvider';
import { tokens } from '../../theme/tokens';
import { TimezoneProvider } from '../../shared/providers/TimezoneProvider';
import { AppTopBar } from './AppTopBar';
import { DeployLockProvider } from '../../features/deployLock/DeployLockProvider';
import { deployLockService } from '../../features/deployLock/deployLockService';

// Flag the environment as act-aware before tests run to suppress React warnings during async renders.
vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);

const httpClientMock = vi.fn();
const notifyMock = vi.fn();
const permissionsMock = vi.fn();
const oidcEnabledMock = vi.fn();
const identityMock = vi.fn();

vi.mock('../../data/httpClient', () => ({
  httpClient: (...args: unknown[]) => httpClientMock(...args),
}));

vi.mock('../../features/deployLock/deployLockService', () => ({
  deployLockService: {
    setLock: vi.fn(),
    releaseLock: vi.fn(),
    subscribe: vi.fn(),
  },
}));

vi.mock('../../shared/hooks/useOidcEnabled', () => ({
  useOidcEnabled: () => oidcEnabledMock(),
}));

vi.mock('../../shared/hooks/useAppTokensAvailable', () => ({
  useAppTokensAvailable: () => false,
}));

vi.mock('../../features/repoCache/RepoCacheSection', () => ({ RepoCacheSection: () => null }));

vi.mock('../../auth/useSession', () => ({
  usePermissions: () => permissionsMock(),
  useIdentity: () => identityMock(),
}));
vi.mock('../../auth/useSignOut', () => ({ useSignOut: () => vi.fn() }));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => notifyMock }));

describe('AppTopBar', () => {
  beforeEach(() => {
    httpClientMock.mockReset();
    notifyMock.mockReset();
    permissionsMock.mockReset();
    oidcEnabledMock.mockReset();
    oidcEnabledMock.mockReturnValue(true);
    identityMock.mockReset();
    identityMock.mockReturnValue({
      identity: { id: 'user-id', fullName: 'Shini4i' },
      isPending: false,
    });
    permissionsMock.mockReturnValue({
      groups: ['devops'], privilegedGroups: ['devops'],
      isPending: false,
    });
    vi.mocked(deployLockService.subscribe).mockImplementation(listener => {
      listener(false);
      return () => undefined;
    });
  });

  describe('navigation highlight', () => {
    const renderAt = async (path: string) => {
      const view = render(
        <ThemeModeProvider>
          <DeployLockProvider>
            <TestRouter initialEntries={[path]}>
              <AppTopBar />
            </TestRouter>
          </DeployLockProvider>
        </ThemeModeProvider>,
      );
      await routerReady();
      return view;
    };

    // The router sets aria-current on its own, so the bar's own highlight is checked too.
    const isHighlighted = (label: string) => {
      const link = screen.getByLabelText(label);
      const marked = getComputedStyle(link).backgroundColor === tokens.appBarActive;
      expect(link.getAttribute('aria-current') === 'page').toBe(marked);
      return marked;
    };

    it('marks Recent as current', async () => {
      await renderAt('/tasks');

      expect(isHighlighted('Recent')).toBe(true);
      expect(isHighlighted('Overview')).toBe(false);
      expect(isHighlighted('History')).toBe(false);
    });

    it('marks Overview as current, and leaves Recent unlit', async () => {
      await renderAt('/overview');

      expect(isHighlighted('Overview')).toBe(true);
      expect(isHighlighted('Recent')).toBe(false);
    });

    // The detail page is not the list, and lighting Recent there would claim it is.
    it('marks nothing as current on a task detail page', async () => {
      await renderAt('/task/abc-123');

      expect(isHighlighted('Recent')).toBe(false);
      expect(isHighlighted('Overview')).toBe(false);
      expect(isHighlighted('History')).toBe(false);
    });
  });

  it('displays version and opens config drawer', async () => {
    httpClientMock.mockResolvedValueOnce({
      data: '1.2.3',
      status: 200,
      headers: {} as HttpResponse<unknown>['headers'],
    });

    render(
      <ThemeModeProvider>
        <DeployLockProvider>
          <TestRouter>
            <AppTopBar />
          </TestRouter>
        </DeployLockProvider>
      </ThemeModeProvider>,
    );
    await routerReady();

    await screen.findByText('1.2.3');

    const user = userEvent.setup();
    await user.click(screen.getByLabelText(/open configuration drawer/i));

    await waitFor(() => {
      expect(screen.getByLabelText(/Workspace configuration drawer/i)).toBeInTheDocument();
    });
  });

  it('names the viewer zone on a dark bar when times are local and the theme is dark', async () => {
    localStorage.setItem('argo-watcher.theme-mode', 'dark');
    localStorage.setItem('argo-watcher:timezone', 'local');
    try {
      render(
        <ThemeModeProvider>
          <TimezoneProvider>
            <DeployLockProvider>
              <TestRouter initialEntries={['/tasks']}>
                <AppTopBar />
              </TestRouter>
            </DeployLockProvider>
          </TimezoneProvider>
        </ThemeModeProvider>,
      );
      await routerReady();

      expect(screen.getByText(/^Local \(.+\)$/)).toBeInTheDocument();
      expect(screen.getByRole('banner')).toHaveStyle({ backgroundColor: tokens.appBarDark });
    } finally {
      localStorage.clear();
    }
  });
});
