import { renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../test/queryClientWrapper';
import { useIdentity, usePermissions } from './useSession';

const { authProviderMock, signOutIfAccessDenied } = vi.hoisted(() => ({
  authProviderMock: {
    getIdentity: vi.fn(),
    getPermissions: vi.fn(),
  },
  signOutIfAccessDenied: vi.fn(),
}));
vi.mock('./authProvider', () => ({ authProvider: authProviderMock }));
vi.mock('./useSignOut', () => ({ useSignOutIfAccessDenied: () => signOutIfAccessDenied }));

describe('useIdentity', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('is pending, with no identity, until the provider answers', () => {
    authProviderMock.getIdentity.mockReturnValue(new Promise(() => undefined));
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useIdentity(), { wrapper });

    expect(result.current).toEqual({ identity: undefined, isPending: true });
  });

  it('returns the identity the provider reports', async () => {
    authProviderMock.getIdentity.mockResolvedValue({ id: 'user-1', email: 'jane@example.com' });
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => useIdentity(), { wrapper });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.identity).toEqual({ id: 'user-1', email: 'jane@example.com' });
  });
});

describe('usePermissions', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    signOutIfAccessDenied.mockResolvedValue(false);
  });

  it('returns the groups and privileged groups the provider reports', async () => {
    authProviderMock.getPermissions.mockResolvedValue({ groups: ['ops'], privilegedGroups: ['admins'] });
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => usePermissions(), { wrapper });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.groups).toEqual(['ops']);
    expect(result.current.privilegedGroups).toEqual(['admins']);
  });

  // The provider answers `[]` when OIDC is off: nobody is privileged then.
  it('reports no groups when the provider returns none', async () => {
    authProviderMock.getPermissions.mockResolvedValue([]);
    const { wrapper } = createQueryClientWrapper();

    const { result } = renderHook(() => usePermissions(), { wrapper });

    await waitFor(() => expect(result.current.isPending).toBe(false));
    expect(result.current.groups).toEqual([]);
    expect(result.current.privilegedGroups).toEqual([]);
  });

  it('sends a failed lookup to the access check', async () => {
    const denied = Object.assign(new Error('denied'), { status: 401 });
    authProviderMock.getPermissions.mockRejectedValue(denied);
    const { wrapper } = createQueryClientWrapper();

    renderHook(() => usePermissions(), { wrapper });

    await waitFor(() => expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied));
  });
});
