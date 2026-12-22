import { InMemoryWebStorage, User, UserManager, WebStorageStateStore } from 'oidc-client-ts';
import { HttpError, isAccessDenied } from '../data/httpError';
import { getBrowserWindow, getLocalStorage } from '../shared/utils';
import type { AuthFailure } from './authFailure';
import {
  describeCallbackError,
  describeIncompleteConfig,
  describeRedirectError,
} from './authFailure';
import { redirectsReleased } from './redirectHold';
import { clearAccessToken, getAccessToken, getTokenVersion, setAccessToken } from './tokenStore';
import {
  fetchServerConfig,
  resetServerConfigCache,
  type ServerConfig,
  type ServerOidcConfig,
} from '../data/serverConfig';

/** What `getPermissions` reports once OIDC is enabled; it reports null otherwise. */
export interface Permissions {
  groups: string[];
  privilegedGroups: string[];
}

/** The signed-in user as `getIdentity` reports it. */
export interface Identity {
  id: string;
  fullName?: string;
  email?: string;
  avatar?: string;
}

let serverConfig: ServerConfig | null = null;
let userManager: UserManager | null = null;
let cachedUserGroups: string[] | null = null;

/** Whether the stored user has a refresh token, the only way to renew off screen. */
let canRenew = false;
/** The renewal and the sign-in under way, shared by every caller that needs one. */
let renewal: Promise<boolean> | null = null;
let signIn: Promise<AuthFailure | null> | null = null;
let signingOut = false;

/**
 * How close to expiry, in seconds, a refused token counts as expired; covers clock skew.
 * At most half the token's lifetime, so a fresh token never counts.
 */
const MAX_ENDING_SECONDS = 60;
let endingSeconds = MAX_ENDING_SECONDS;

/** How long a redirect may take to leave the page before it counts as cancelled. */
export const REDIRECT_TIMEOUT_MS = 30_000;

/** Waits for a redirect, which never settles when the user stops the navigation. */
const leavePage = (redirect: Promise<void>): Promise<void> =>
  Promise.race([
    redirect,
    new Promise<void>(resolve => {
      setTimeout(resolve, REDIRECT_TIMEOUT_MS);
    }),
  ]);

/** Reads the `groups` claim from the ID-token profile, not from userinfo. */
const extractProfileGroups = (user: User): string[] => {
  const groups = (user.profile as { groups?: unknown }).groups;
  return Array.isArray(groups) ? [...(groups as string[])] : [];
};

/** Clears cached group membership (e.g. on logout, token renewal, or auth failure). */
const clearUserGroupsCache = () => {
  cachedUserGroups = null;
};

/** Makes a signed-in or renewed user's token the current one. */
const acceptUser = (user: User) => {
  canRenew = Boolean(user.refresh_token);
  endingSeconds = Math.min(MAX_ENDING_SECONDS, (user.expires_in ?? Infinity) / 2);
  setAccessToken(user.access_token);
  // Membership may have changed since the previous token.
  clearUserGroupsCache();
};

/**
 * Resolves group membership from the provider's userinfo endpoint — the SAME
 * source the backend uses for its privileged-group check — so the UI's button
 * gating always agrees with server-side enforcement. This does not depend on a
 * requested scope or on groups being present in the ID token. Falls back to the
 * ID-token `groups` claim when the userinfo call fails.
 */
const loadGroups = async (manager: UserManager, user: User): Promise<string[]> => {
  try {
    const userinfoEndpoint = await manager.metadataService.getUserInfoEndpoint();
    const response = await fetch(userinfoEndpoint, {
      headers: {
        Authorization: `Bearer ${user.access_token}`,
        Accept: 'application/json',
      },
    });
    if (response.ok) {
      const info = (await response.json()) as { groups?: unknown };
      if (Array.isArray(info.groups)) {
        return [...(info.groups as string[])];
      }
    }
  } catch (error) {
    console.warn('[auth] Failed to load groups from userinfo; falling back to token claims.', error);
  }
  return extractProfileGroups(user);
};

const ensureGroups = async (manager: UserManager, user: User): Promise<string[]> => {
  if (cachedUserGroups) {
    return cachedUserGroups;
  }
  cachedUserGroups = await loadGroups(manager, user);
  return cachedUserGroups;
};

/**
 * The app's base URL, used as the OIDC redirect and post-logout URIs. With no
 * browser window (SSR/tests) it returns the normalized base path alone.
 */
const appBaseUrl = (): string => {
  const base = import.meta.env.BASE_URL ?? '/';
  const normalizedBase = base.startsWith('/') ? base : `/${base}`;
  const relativeBase = normalizedBase.endsWith('/') ? normalizedBase : `${normalizedBase}/`;
  const browserWindow = getBrowserWindow();
  const origin = browserWindow?.location.origin;
  return origin ? new URL(relativeBase, origin).toString() : relativeBase;
};

/** Returns the current in-app path (pathname + search) to restore after login. */
const currentPath = (): string | undefined => {
  const browserWindow = getBrowserWindow();
  if (!browserWindow) {
    return undefined;
  }
  return `${browserWindow.location.pathname}${browserWindow.location.search}`;
};

// Caches what the shared fetch returns, so the synchronous readers below (which run
// while rendering an error, with no chance to await) see the same configuration.
const loadServerConfig = async (): Promise<ServerConfig> => {
  serverConfig = await fetchServerConfig();
  return serverConfig;
};

/**
 * Blank counts as missing because the server applies the same rule (it refuses to
 * start when the issuer or client id trims to empty), and because a whitespace
 * issuer would otherwise reach discovery and be reported as an unreachable
 * provider instead of the configuration mistake it is.
 */
const requiredOidcField = (value: unknown): string | undefined => {
  const trimmed = typeof value === 'string' ? value.trim() : '';
  return trimmed || undefined;
};

/** Names the missing fields in configuration-key form, for a user-facing message. */
const missingOidcFields = (config: ServerOidcConfig): string[] =>
  [
    !requiredOidcField(config.issuer_url) && 'issuer_url',
    !requiredOidcField(config.client_id) && 'client_id',
  ].filter((field): field is string => typeof field === 'string');

const assertOidcFields = (config: ServerOidcConfig) => {
  if (missingOidcFields(config).length > 0) {
    throw new HttpError('OIDC configuration is incomplete', 500, config);
  }
};

/**
 * Exchanges the refresh token for a new access token without leaving the page.
 *
 * @returns whether the session was renewed; false at once without a refresh token
 */
const renewSession = (manager: UserManager): Promise<boolean> => {
  if (!canRenew || signingOut) {
    return Promise.resolve(false);
  }
  renewal ??= manager
    .signinSilent()
    .then(user => {
      if (user) {
        acceptUser(user);
      }
      return Boolean(user);
    })
    .catch((error: unknown) => {
      console.warn('[auth] Background token renewal failed.', error);
      return false;
    })
    .finally(() => {
      renewal = null;
    });
  return renewal;
};

/**
 * Returns null when OIDC is disabled server-side.
 *
 * Tokens are held in an in-memory store (never localStorage) to preserve the
 * original security posture: on a full page reload the in-memory user is gone and
 * the session is recovered by a redirect through the IdP's SSO cookie. The
 * state store (localStorage) still carries the PKCE state across the login
 * redirect, which is what the authorization-code exchange requires.
 */
const ensureUserManager = async (): Promise<UserManager | null> => {
  const config = await loadServerConfig();
  if (!config.oidc?.enabled) {
    return null;
  }

  assertOidcFields(config.oidc);

  if (!userManager) {
    const redirectUri = appBaseUrl();
    userManager = new UserManager({
      // Normalized, not raw: assertOidcFields has established both are non-blank,
      // and surrounding whitespace would otherwise be sent to the provider.
      authority: requiredOidcField(config.oidc.issuer_url)!,
      client_id: requiredOidcField(config.oidc.client_id)!,
      redirect_uri: redirectUri,
      post_logout_redirect_uri: redirectUri,
      response_type: 'code',
      // Applies to both provider redirects. The default ('assign') would leave the
      // authorize URL in browser history, where a Back press re-authorizes off the
      // SSO cookie and forwards straight back.
      redirectMethod: 'replace',
      // Request only universally-valid standard scopes. Requesting a `groups`
      // scope would break login on any provider (e.g. a Keycloak client without
      // a registered `groups` client scope) that rejects unknown scopes with
      // invalid_scope. Group membership is read from the ID token `groups` claim
      // (populated by the provider's group mapper, as the OIDC guide requires);
      // the backend independently enforces groups via the userinfo endpoint.
      scope: 'openid profile email',
      // The library's renewal opens an iframe when there is no refresh token, and browsers
      // withhold the provider's cookies there. renewSession does the renewing instead.
      automaticSilentRenew: false,
      stateStore: new WebStorageStateStore({ store: getLocalStorage() }),
      userStore: new WebStorageStateStore({ store: new InMemoryWebStorage() }),
    });

    const manager = userManager;
    manager.events.addUserLoaded(acceptUser);
    manager.events.addUserUnloaded(() => {
      canRenew = false;
      clearAccessToken();
      clearUserGroupsCache();
    });
    manager.events.addAccessTokenExpiring(() => {
      void renewSession(manager);
    });
  }

  return userManager;
};

/**
 * Recognizing the `error` form matters as much as `code`: otherwise an error
 * response (denied consent, `login_required`, …) is not consumed and bootstrap
 * starts a fresh sign-in, bouncing between the app and the provider.
 */
const isRedirectCallback = (): boolean => {
  const browserWindow = getBrowserWindow();
  if (!browserWindow) {
    return false;
  }
  const params = new URLSearchParams(browserWindow.location.search);
  return params.has('state') && (params.has('code') || params.has('error'));
};

const replaceUrl = (target: string) => {
  const browserWindow = getBrowserWindow();
  if (browserWindow) {
    browserWindow.history.replaceState({}, browserWindow.document.title, target);
  }
};

/**
 * On success the browser returns to the pre-login path carried in `url_state`.
 * On failure the response is still consumed — the query is stripped so a reload
 * cannot re-trigger it — and the reason is reported for the caller to show
 * instead of retrying.
 *
 * @returns the failure to show the user, or null once a session exists.
 */
const completeSignin = async (manager: UserManager): Promise<AuthFailure | null> => {
  try {
    const user = await manager.signinRedirectCallback();
    acceptUser(user);
    replaceUrl((typeof user.url_state === 'string' && user.url_state) || appBaseUrl());
    return null;
  } catch (error) {
    console.warn('[auth] OIDC sign-in callback returned an error; not retrying automatically.', error);
    replaceUrl(appBaseUrl());
    return describeCallbackError(error);
  }
};

const isEnding = (user: User): boolean =>
  Boolean(user.expired) ||
  (user.expires_in !== undefined && user.expires_in <= endingSeconds);

/**
 * Sends the browser to the provider, to return to the page it is on. Waits while the page
 * is held, and stays when the session was renewed or a sign-out started meanwhile.
 *
 * @returns the failure to show the user, or null
 */
const redirectToSignIn = (manager: UserManager): Promise<AuthFailure | null> => {
  const leave = async (): Promise<AuthFailure | null> => {
    await redirectsReleased();
    const user = await manager.getUser();
    if (signingOut || (user && !isEnding(user))) {
      return null;
    }

    clearAccessToken();
    clearUserGroupsCache();
    try {
      await leavePage(manager.signinRedirect({ url_state: currentPath() }));
    } catch (error) {
      console.warn('[auth] Failed to initiate the OIDC login redirect.', error);
      return describeRedirectError(error, serverConfig?.oidc?.issuer_url);
    }
    return null;
  };

  signIn ??= leave().finally(() => {
    signIn = null;
  });
  return signIn;
};

/**
 * Renews an expired session in the background when it can, and otherwise sends the
 * browser to the provider. NEVER rejects for an unauthenticated user: rejecting would
 * read as a failed check, not a sign-in.
 *
 * @returns the failure to show the user, or null when a session exists or the
 * browser is on its way to the provider.
 */
const ensureAuthenticated = async (manager: UserManager): Promise<AuthFailure | null> => {
  const user = await manager.getUser();
  if (user && !user.expired) {
    setAccessToken(user.access_token);
    return null;
  }

  if (await renewSession(manager)) {
    return null;
  }
  return redirectToSignIn(manager);
};

/**
 * Only the one cause an operator can act on becomes a displayable failure: OIDC
 * enabled without the fields it needs. Anything else (a configuration request
 * that did not answer) reports null so the app still renders.
 */
const incompleteConfigFailure = (): AuthFailure | null => {
  const oidc = serverConfig?.oidc;
  if (!oidc?.enabled) {
    return null;
  }
  const missing = missingOidcFields(oidc);
  return missing.length > 0 ? describeIncompleteConfig(missing) : null;
};

interface BootstrapOptions {
  /**
   * Invoked once the server configuration confirms OIDC is enabled, before any
   * provider round trip. Never called for auth-less deployments, which lets the
   * caller keep sign-in-specific UI off screen until a sign-in is actually
   * happening. Runs before the returned promise settles.
   */
  readonly onOidcEnabled?: () => void;
}

/**
 * Must run before the React tree is mounted.
 *
 * The authorization-code callback (`?code=...&state=...`) must be consumed while
 * it is still on the URL: the SPA router performs its default index redirect
 * (`/` -> `/tasks`) the moment it mounts, which would strip those params. Handling
 * the callback here, before render, exchanges the code reliably.
 *
 * OIDC is OPTIONAL: when disabled server-side, this returns without building a
 * UserManager or redirecting, so auth-less deployments render exactly as before.
 *
 * @returns a failure the caller should show instead of mounting the app, or null
 * when the app can render — either because a session exists, because the browser
 * is leaving for the provider, or because OIDC is not in use. A configuration
 * request that merely failed reports null: a restarting backend must still render
 * the app, and checkAuth re-runs the same path on mount.
 */
export const bootstrapAuth = async ({
  onOidcEnabled,
}: BootstrapOptions = {}): Promise<AuthFailure | null> => {
  let manager: UserManager | null = null;

  try {
    manager = await ensureUserManager();
  } catch (error) {
    console.warn('[auth] Eager authentication bootstrap failed; deferring to checkAuth.', error);
    return incompleteConfigFailure();
  }

  if (!manager) {
    setAccessToken(null);
    clearUserGroupsCache();
    return null;
  }

  // Guarded: this callback only drives presentation, so a throw from it must not
  // cancel the sign-in or be reported as an authentication failure.
  try {
    onOidcEnabled?.();
  } catch (error) {
    console.warn('[auth] onOidcEnabled callback threw; continuing with sign-in.', error);
  }

  if (isRedirectCallback()) {
    return completeSignin(manager);
  }

  return ensureAuthenticated(manager);
};

/**
 * SHA-256 Gravatar URL, or undefined without an email or WebCrypto (which is
 * absent outside a secure context). `d=404` so an address with no Gravatar fails
 * the image load and the badge falls back to the initial.
 */
const gravatarUrl = async (email?: string): Promise<string | undefined> => {
  const normalized = email?.trim().toLowerCase();
  const subtle = globalThis.crypto?.subtle;
  if (!normalized || !subtle) {
    return undefined;
  }

  // An optional avatar must never cost the identity it decorates.
  const digest = await subtle
    .digest('SHA-256', new TextEncoder().encode(normalized))
    .catch(() => undefined);
  if (!digest) {
    return undefined;
  }

  const hash = Array.from(new Uint8Array(digest))
    .map(byte => byte.toString(16).padStart(2, '0'))
    .join('');
  return `https://www.gravatar.com/avatar/${hash}?s=80&d=404`;
};

/** The session, as the app's hooks use it. Without OIDC it is anonymous and never redirects. */
export const authProvider = {
  /** Ends the session here and at the provider, once nothing holds the page. */
  async logout() {
    signingOut = true;
    try {
      const manager = await ensureUserManager();
      await redirectsReleased();
      // A renewal that finished later would store the user again.
      await renewal;
      clearAccessToken();
      clearUserGroupsCache();

      if (!manager) {
        return;
      }
      try {
        // Removes the stored user itself, after reading the ID token it sends as a hint.
        await leavePage(manager.signoutRedirect());
      } catch (error) {
        // A provider without an end-session endpoint must not break local logout.
        console.warn('[auth] Provider sign-out redirect failed; cleared local session.', error);
      }
    } finally {
      signingOut = false;
    }
  },

  async checkAuth() {
    // Throws only for genuine failures (config errors, unreachable backend). An
    // unauthenticated user is redirected rather than rejected — see ensureAuthenticated.
    const manager = await ensureUserManager();
    if (!manager) {
      setAccessToken(null);
      clearUserGroupsCache();
      return;
    }
    // Any failure it reports is left on the console: the app is already mounted by
    // the time checkAuth runs, and tearing a running session down over a failed
    // renewal is the bouncing this provider avoids. Bootstrap is what surfaces a
    // failure on screen, before the app exists.
    await ensureAuthenticated(manager);
  },

  /**
   * Decides whether a failed request ends the session. A 401 or 403 first tries to save it:
   * a token replaced since the request was sent is left alone, a refresh token is used, and
   * an expired token leads to a sign-in instead of a sign-out.
   *
   * @param retried whether the request was already repeated after an earlier refusal,
   * which makes this one final
   * @returns when there is no reason to sign out; a first refusal is then worth repeating
   * @throws the error itself when the session is over; its token has been cleared
   */
  async checkError(error: unknown, retried = false): Promise<void> {
    if (!isAccessDenied(error)) {
      return;
    }

    const { tokenVersion } = error;
    const outdated = tokenVersion !== undefined && tokenVersion !== getTokenVersion();
    if (userManager && !retried && !signingOut) {
      if (getAccessToken() && outdated) {
        return;
      }
      if (await renewSession(userManager)) {
        return;
      }
      const user = await userManager.getUser();
      if (!user || isEnding(user)) {
        await redirectToSignIn(userManager);
        return;
      }
    }
    // A repeat sent without the current token proves nothing about the session.
    if (userManager && retried && !signingOut && (outdated || !getAccessToken())) {
      return;
    }

    clearAccessToken();
    clearUserGroupsCache();
    throw error;
  },

  async getPermissions(): Promise<Permissions | null> {
    const config = await loadServerConfig();
    if (!config.oidc?.enabled) {
      return null;
    }

    const manager = await ensureUserManager();
    if (!manager) {
      return null;
    }

    const privilegedGroups = config.oidc.privileged_groups ?? [];
    let user = await manager.getUser();
    if (!user || user.expired) {
      await ensureAuthenticated(manager);
      user = await manager.getUser();
    }
    if (!user || user.expired) {
      return { groups: [], privilegedGroups };
    }

    const groups = await ensureGroups(manager, user);
    return { groups, privilegedGroups };
  },

  async getIdentity(): Promise<Identity> {
    const manager = await ensureUserManager();
    if (!manager) {
      return { id: 'anonymous', fullName: 'Anonymous', email: undefined, avatar: undefined };
    }

    const user = await manager.getUser();
    const profile = user?.profile;
    const id = profile?.sub ?? 'unknown';
    // || not ??: a provider that concatenates absent given/family names sends an
    // empty string, which must fall through to the next claim.
    const fullName = profile?.name || profile?.preferred_username || undefined;
    const email = profile?.email || undefined;
    const avatar =
      profile?.picture ||
      (serverConfig?.oidc?.gravatar_fallback ? await gravatarUrl(email) : undefined);

    return { id, fullName, email, avatar };
  },
};

export const __testing = {
  reset() {
    resetServerConfigCache();
    serverConfig = null;
    userManager = null;
    canRenew = false;
    endingSeconds = MAX_ENDING_SECONDS;
    renewal = null;
    signIn = null;
    signingOut = false;
    clearAccessToken();
    clearUserGroupsCache();
  },
  appBaseUrl,
};
