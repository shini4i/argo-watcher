import { renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../test/queryClientWrapper';
import { useSignOut, useSignOutIfAccessDenied } from './useSignOut';

const { authProviderMock, notify } = vi.hoisted(() => ({
  authProviderMock: {
    logout: vi.fn(),
    checkAuth: vi.fn(),
    checkError: vi.fn(),
  },
  notify: vi.fn(),
}));
vi.mock('./authProvider', () => ({ authProvider: authProviderMock }));
vi.mock('../shared/providers/NotificationProvider', () => ({ useNotify: () => notify }));

const deniedError = (status: number) => Object.assign(new Error('denied'), { status });

describe('useSignOut', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    authProviderMock.logout.mockResolvedValue(undefined);
    authProviderMock.checkAuth.mockResolvedValue(undefined);
  });

  it('signs out at the provider and empties the query cache', async () => {
    const { queryClient, wrapper } = createQueryClientWrapper();
    queryClient.setQueryData(['auth', 'identity'], { id: 'user-1' });
    const { result } = renderHook(() => useSignOut(), { wrapper });

    await result.current();

    expect(authProviderMock.logout).toHaveBeenCalledTimes(1);
    expect(queryClient.getQueryData(['auth', 'identity'])).toBeUndefined();
  });

  // A provider sign-out that did not leave the page must still end on the sign-in screen.
  it('re-checks the session after signing out', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOut(), { wrapper });

    await result.current();

    expect(authProviderMock.checkAuth).toHaveBeenCalledTimes(1);
    expect(authProviderMock.checkAuth.mock.invocationCallOrder[0]).toBeGreaterThan(
      authProviderMock.logout.mock.invocationCallOrder[0],
    );
  });

  it('never rejects, so a menu click cannot raise an unhandled rejection', async () => {
    authProviderMock.logout.mockRejectedValue(new Error('config unreachable'));
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOut(), { wrapper });

    await expect(result.current()).resolves.toBeUndefined();
    expect(warn).toHaveBeenCalled();
    warn.mockRestore();
  });
});

describe('useSignOutIfAccessDenied', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    authProviderMock.logout.mockResolvedValue(undefined);
    authProviderMock.checkAuth.mockResolvedValue(undefined);
    // The real provider's rule: reject a 401 or 403, accept anything else.
    authProviderMock.checkError.mockImplementation(async (error: { status?: number }) => {
      if (error.status === 401 || error.status === 403) {
        throw error;
      }
    });
  });

  it('leaves the session alone for an error that is not an access denial', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOutIfAccessDenied(), { wrapper });

    await expect(result.current(deniedError(500))).resolves.toBe(false);
    expect(authProviderMock.logout).not.toHaveBeenCalled();
    expect(notify).not.toHaveBeenCalled();
  });

  it.each([401, 403])('signs out and says so on a %i', async status => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOutIfAccessDenied(), { wrapper });

    await expect(result.current(deniedError(status))).resolves.toBe(true);

    expect(notify).toHaveBeenCalledWith('Your session has ended, please reconnect.', { type: 'error' });
    await waitFor(() => expect(authProviderMock.logout).toHaveBeenCalledTimes(1));
  });

  it('tells the check when the refused request was already a repeat', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOutIfAccessDenied(), { wrapper });
    const error = deniedError(500);

    await result.current(error, true);

    expect(authProviderMock.checkError).toHaveBeenCalledWith(error, true);
  });

  it('signs out again for a denial after the previous sign-out finished', async () => {
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOutIfAccessDenied(), { wrapper });

    await result.current(deniedError(401));
    await waitFor(() => expect(authProviderMock.checkAuth).toHaveBeenCalledTimes(1));
    await result.current(deniedError(403));

    await waitFor(() => expect(authProviderMock.logout).toHaveBeenCalledTimes(2));
    expect(notify).toHaveBeenCalledTimes(2);
  });

  // Several reads fail together when a token expires; one sign-out must handle them all.
  it('signs out once for denials that arrive together', async () => {
    let finishLogout: () => void = () => undefined;
    authProviderMock.logout.mockReturnValue(
      new Promise<void>(resolve => {
        finishLogout = resolve;
      }),
    );
    const { wrapper } = createQueryClientWrapper();
    const { result } = renderHook(() => useSignOutIfAccessDenied(), { wrapper });

    await Promise.all([result.current(deniedError(401)), result.current(deniedError(401))]);
    finishLogout();

    await waitFor(() => expect(authProviderMock.checkAuth).toHaveBeenCalledTimes(1));
    expect(authProviderMock.logout).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledTimes(1);
  });
});
