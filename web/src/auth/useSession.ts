import { useQuery } from '@tanstack/react-query';
import { authProvider, type Identity, type Permissions } from './authProvider';
import { useAccessCheckedRead } from './useAccessCheckedRead';

// Group membership and the profile change rarely, so a session read stays fresh for five minutes.
const SESSION_STALE_TIME_MS = 5 * 60 * 1000;

/**
 * @description The signed-in user. Anonymous mode reports an `anonymous` identity.
 * @returns `identity`, undefined until the provider answers, and `isPending`
 */
export const useIdentity = (): { identity: Identity | undefined; isPending: boolean } => {
  const { data, isPending } = useQuery({
    queryKey: ['auth', 'identity'],
    queryFn: () => authProvider.getIdentity(),
    staleTime: SESSION_STALE_TIME_MS,
  });
  return { identity: data, isPending };
};

const NO_GROUPS: readonly string[] = [];

/**
 * @description The user's groups and the server's privileged groups, for
 * hiding controls only privileged users may use. Both are empty while loading
 * and when OIDC is off. A 401 or 403 signs the user out.
 * @returns `groups`, `privilegedGroups` and `isPending`
 */
export const usePermissions = (): {
  groups: readonly string[];
  privilegedGroups: readonly string[];
  isPending: boolean;
} => {
  const checkedRead = useAccessCheckedRead();
  const { data, isPending } = useQuery({
    queryKey: ['auth', 'permissions'],
    queryFn: () => checkedRead(() => authProvider.getPermissions({})),
    staleTime: SESSION_STALE_TIME_MS,
  });
  const permissions = data as Partial<Permissions> | undefined;
  return {
    groups: permissions?.groups ?? NO_GROUPS,
    privilegedGroups: permissions?.privilegedGroups ?? NO_GROUPS,
    isPending,
  };
};
