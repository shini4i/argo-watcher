import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { holdRedirects } from './redirectHold';
import { getAccessToken, getTokenVersion, setAccessToken } from './tokenStore';

const { events, manager, MockUserManager } = vi.hoisted(() => {
  const events = {
    addUserLoaded: vi.fn(),
    addUserUnloaded: vi.fn(),
    addAccessTokenExpiring: vi.fn(),
  };
  const manager = {
    signinRedirect: vi.fn(),
    signinSilent: vi.fn(),
    signoutRedirect: vi.fn(),
    getUser: vi.fn(),
    events,
    metadataService: { getUserInfoEndpoint: vi.fn() },
  };
  return { events, manager, MockUserManager: vi.fn(function MockUserManager() { return manager; }) };
});

vi.mock('oidc-client-ts', () => ({
  UserManager: MockUserManager,
  WebStorageStateStore: class {},
  InMemoryWebStorage: class {},
}));

const { authProvider, REDIRECT_TIMEOUT_MS, __testing } = await import('./authProvider');

const plainUser = (overrides: Record<string, unknown> = {}) => ({
  access_token: 'token',
  expired: false,
  profile: { sub: 'user-id', groups: ['admins'] },
  ...overrides,
});
const refreshable = (overrides: Record<string, unknown> = {}) =>
  plainUser({ refresh_token: 'refresh', ...overrides });
const renewed = () => refreshable({ access_token: 'renewed' });
const denied = (tokenVersion?: number) => ({ status: 401, tokenVersion });

/** Lets every already-queued promise callback run. */
const settle = () => new Promise(resolve => setTimeout(resolve, 0));
const never = () => new Promise(() => undefined);

const raiseUserLoaded = (user: unknown) => events.addUserLoaded.mock.lastCall?.[0](user);
const raiseUserUnloaded = () => events.addUserUnloaded.mock.lastCall?.[0]();
const raiseTokenExpiring = () => events.addAccessTokenExpiring.mock.lastCall?.[0]();

/** Opens a session as the library does: a stored user, announced by its loaded event. */
const openSession = async (user: Record<string, unknown>) => {
  manager.getUser.mockResolvedValue(user);
  await authProvider.checkAuth();
  raiseUserLoaded(user);
};

describe('session recovery', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    __testing.reset();
    manager.signinRedirect.mockReset().mockResolvedValue(undefined);
    manager.signoutRedirect.mockReset().mockResolvedValue(undefined);
    manager.signinSilent.mockReset();
    manager.metadataService.getUserInfoEndpoint.mockRejectedValue(new Error('not under test'));
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () =>
      Response.json({
        oidc: {
          enabled: true,
          issuer_url: 'https://idp.example.com/realms/demo',
          client_id: 'argo',
          privileged_groups: ['admins'],
        },
      }),
    );
  });

  describe('background renewal', () => {
    // The library's own renewal falls back to an iframe when there is no refresh token.
    it('is not left to the library', async () => {
      await openSession(plainUser());

      expect(MockUserManager).toHaveBeenCalledWith(
        expect.objectContaining({ automaticSilentRenew: false }),
      );
    });

    it('runs before expiry when there is a refresh token', async () => {
      await openSession(refreshable());
      manager.signinSilent.mockResolvedValue(renewed());

      raiseTokenExpiring();
      await settle();

      expect(getAccessToken()).toBe('renewed');
    });

    it('does not run without a refresh token', async () => {
      await openSession(plainUser());

      raiseTokenExpiring();

      expect(manager.signinSilent).not.toHaveBeenCalled();
    });

    it('runs again for the next expiry', async () => {
      await openSession(refreshable());
      manager.signinSilent
        .mockResolvedValueOnce(renewed())
        .mockResolvedValueOnce(refreshable({ access_token: 'renewed again' }));

      raiseTokenExpiring();
      await settle();
      raiseTokenExpiring();
      await settle();

      expect(getAccessToken()).toBe('renewed again');
    });

    it('stops once the user is gone', async () => {
      await openSession(refreshable());

      raiseUserUnloaded();
      raiseTokenExpiring();

      expect(manager.signinSilent).not.toHaveBeenCalled();
    });
  });

  describe('a refused request', () => {
    it.each([401, 403])('is recovered from on a %i, unless it was already repeated', async status => {
      await openSession(refreshable());
      manager.signinSilent.mockResolvedValue(renewed());
      const refusal = () => ({ status, tokenVersion: getTokenVersion() });

      await expect(authProvider.checkError(refusal())).resolves.toBeUndefined();
      await expect(authProvider.checkError(refusal(), true)).rejects.toMatchObject({ status });
      expect(getAccessToken()).toBeNull();
    });

    // checkAuth stores the same token on every navigation.
    it('is not mistaken for an outdated one after a navigation', async () => {
      await openSession(refreshable());
      manager.signinSilent.mockResolvedValue(renewed());
      const used = getTokenVersion();
      await authProvider.checkAuth();

      await authProvider.checkError(denied(used));

      expect(manager.signinSilent).toHaveBeenCalledTimes(1);
    });

    it('does not count a cleared token as a replacement', async () => {
      await openSession(plainUser());
      const used = getTokenVersion();
      setAccessToken(null);

      await expect(authProvider.checkError(denied(used))).rejects.toMatchObject({ status: 401 });
    });

    it('keeps the session when its token has since been replaced', async () => {
      await openSession(refreshable());
      const used = getTokenVersion();
      setAccessToken('newer');

      await expect(authProvider.checkError(denied(used))).resolves.toBeUndefined();

      expect(getAccessToken()).toBe('newer');
      expect(manager.signinSilent).not.toHaveBeenCalled();
    });

    it('shares one renewal with others refused at the same time', async () => {
      await openSession(refreshable());
      manager.signinSilent.mockResolvedValue(renewed());
      const used = getTokenVersion();

      await Promise.all([
        authProvider.checkError(denied(used)),
        authProvider.checkError(denied(used)),
      ]);

      expect(manager.signinSilent).toHaveBeenCalledTimes(1);
      expect(getAccessToken()).toBe('renewed');
    });

    it('ends the session when the token cannot be renewed', async () => {
      await openSession(refreshable());
      manager.signinSilent.mockRejectedValue(new Error('invalid_grant'));

      await expect(authProvider.checkError(denied(getTokenVersion()))).rejects.toMatchObject({
        status: 401,
      });

      expect(getAccessToken()).toBeNull();
      expect(manager.signinRedirect).not.toHaveBeenCalled();
    });

    it('ends the session when it was refused again after a renewal', async () => {
      await openSession(refreshable());

      await expect(authProvider.checkError(denied(getTokenVersion()), true)).rejects.toMatchObject({
        status: 401,
      });

      expect(manager.signinSilent).not.toHaveBeenCalled();
    });

    // Expiry is not a rejection: the provider's own session may still be live.
    it.each([{ expired: true }, { expires_in: 30 }])(
      'leads to a sign-in, not a sign-out, when the token is at its end: %o',
      async lifetime => {
        await openSession(plainUser());
        manager.getUser.mockResolvedValue(plainUser(lifetime));

        await authProvider.checkError(denied(getTokenVersion()));

        expect(manager.signinRedirect).toHaveBeenCalledTimes(1);
      },
    );
  });

  describe('a refused request without a usable token', () => {
    it('joins the sign-in when there is no session at all', async () => {
      await openSession(plainUser());
      manager.getUser.mockResolvedValue(null);

      await expect(authProvider.checkError(denied(getTokenVersion()))).resolves.toBeUndefined();

      expect(manager.signinRedirect).toHaveBeenCalledTimes(1);
    });

    // The repeat went out without a token, because the sign-in did not get anywhere.
    it('does not sign out when the repeat carried no token', async () => {
      await openSession(plainUser());
      setAccessToken(null);

      await expect(
        authProvider.checkError(denied(getTokenVersion()), true),
      ).resolves.toBeUndefined();
    });

    it('leaves alone a session renewed while the repeat was under way', async () => {
      await openSession(plainUser());
      const used = getTokenVersion();
      setAccessToken('newer');

      await authProvider.checkError(denied(used), true);

      expect(getAccessToken()).toBe('newer');
    });

    // Otherwise the provider's live session would send the browser straight back, forever.
    it('signs out when a short-lived token is refused while still fresh', async () => {
      await openSession(plainUser({ expires_in: 50 }));

      await expect(authProvider.checkError(denied(getTokenVersion()))).rejects.toMatchObject({
        status: 401,
      });

      expect(manager.signinRedirect).not.toHaveBeenCalled();
    });
  });

  // Pressing Stop cancels the navigation, and the library then never settles its promise.
  describe('a redirect that never leaves the page', () => {
    beforeEach(() => {
      vi.useFakeTimers();
    });
    afterEach(() => {
      vi.useRealTimers();
    });

    it('lets a later check start the sign-in again', async () => {
      await openSession(plainUser());
      manager.getUser.mockResolvedValue(null);
      manager.signinRedirect.mockImplementation(never);
      void authProvider.checkAuth();
      await vi.advanceTimersByTimeAsync(REDIRECT_TIMEOUT_MS);

      void authProvider.checkAuth();
      await vi.advanceTimersByTimeAsync(0);

      expect(manager.signinRedirect).toHaveBeenCalledTimes(2);
    });

    it('lets a check sign in after a sign-out went nowhere', async () => {
      await openSession(plainUser());
      manager.signoutRedirect.mockImplementation(never);
      const signOut = authProvider.logout();
      manager.getUser.mockResolvedValue(null);
      await vi.advanceTimersByTimeAsync(REDIRECT_TIMEOUT_MS);
      await signOut;

      await authProvider.checkAuth();

      expect(manager.signinRedirect).toHaveBeenCalledTimes(1);
    });
  });

  describe('an expired session', () => {
    it('is renewed in the background, and its groups are still reported', async () => {
      await openSession(refreshable());
      manager.getUser.mockResolvedValue(refreshable({ expired: true }));
      manager.signinSilent.mockImplementation(async () => {
        manager.getUser.mockResolvedValue(renewed());
        return renewed();
      });

      const permissions = await authProvider.getPermissions();

      expect(permissions?.groups).toEqual(['admins']);
      expect(manager.signinRedirect).not.toHaveBeenCalled();
    });

    it('starts one sign-in for checks that arrive together', async () => {
      await openSession(plainUser());
      manager.getUser.mockResolvedValue(null);
      manager.signinRedirect.mockImplementation(never);

      void authProvider.checkAuth();
      void authProvider.checkAuth();
      await settle();

      expect(manager.signinRedirect).toHaveBeenCalledTimes(1);
    });

    it('can start a sign-in again after one failed', async () => {
      await openSession(plainUser());
      manager.getUser.mockResolvedValue(null);
      manager.signinRedirect.mockRejectedValueOnce(new Error('unreachable'));

      await authProvider.checkAuth();
      await authProvider.checkAuth();

      expect(manager.signinRedirect).toHaveBeenCalledTimes(2);
    });

    it('starts no sign-in while the browser is leaving to sign out', async () => {
      await openSession(plainUser());
      manager.signoutRedirect.mockImplementation(never);
      void authProvider.logout();
      manager.getUser.mockResolvedValue(null);
      await settle();

      await authProvider.checkAuth();

      expect(manager.signoutRedirect).toHaveBeenCalledTimes(1);
      expect(manager.signinRedirect).not.toHaveBeenCalled();
    });
  });

  describe('a sign-out', () => {
    it('still ends the session, and allows a new sign-in, when the provider has none', async () => {
      await openSession(plainUser());
      manager.signoutRedirect.mockRejectedValue(new Error('No end session endpoint'));

      await expect(authProvider.logout()).resolves.toBeUndefined();
      expect(getAccessToken()).toBeNull();

      manager.getUser.mockResolvedValue(null);
      await authProvider.checkAuth();
      expect(manager.signinRedirect).toHaveBeenCalledTimes(1);
    });

    it('waits for a renewal under way, which would store the user again', async () => {
      await openSession(refreshable());
      let finishRenewal: (user: unknown) => void = () => undefined;
      manager.signinSilent.mockReturnValue(
        new Promise(resolve => {
          finishRenewal = resolve;
        }),
      );
      raiseTokenExpiring();

      const signOut = authProvider.logout();
      await settle();
      const callsDuringRenewal = manager.signoutRedirect.mock.calls.length;
      finishRenewal(renewed());
      await signOut;

      expect(callsDuringRenewal).toBe(0);
      expect(manager.signoutRedirect).toHaveBeenCalledTimes(1);
      expect(getAccessToken()).toBeNull();
    });

    it('is not undone by a renewal while it waits', async () => {
      await openSession(refreshable());
      const release = holdRedirects();
      const signOut = authProvider.logout();

      raiseTokenExpiring();
      await expect(authProvider.checkError(denied(getTokenVersion()))).rejects.toMatchObject({
        status: 401,
      });
      expect(manager.signinSilent).not.toHaveBeenCalled();

      release();
      await signOut;
    });
  });

  describe('a held page', () => {
    it('is not left for a sign-in until released', async () => {
      await openSession(plainUser());
      manager.getUser.mockResolvedValue(null);
      const release = holdRedirects();

      const check = authProvider.checkAuth();
      await settle();
      const callsWhileHeld = manager.signinRedirect.mock.calls.length;
      release();
      await check;

      expect(callsWhileHeld).toBe(0);
      expect(manager.signinRedirect).toHaveBeenCalledTimes(1);
    });

    it('is not left for a sign-out until released', async () => {
      await openSession(plainUser());
      const release = holdRedirects();

      const signOut = authProvider.logout();
      await settle();
      const callsWhileHeld = manager.signoutRedirect.mock.calls.length;
      release();
      await signOut;

      expect(callsWhileHeld).toBe(0);
      expect(manager.signoutRedirect).toHaveBeenCalledTimes(1);
    });

    it('stays when the session was renewed meanwhile', async () => {
      await openSession(plainUser());
      manager.getUser.mockResolvedValue(null);
      const release = holdRedirects();
      const check = authProvider.checkAuth();
      await settle();

      manager.getUser.mockResolvedValue(plainUser());
      release();
      await check;

      expect(manager.signinRedirect).not.toHaveBeenCalled();
    });
  });
});
