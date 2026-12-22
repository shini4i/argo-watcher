import { useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { useNotify } from '../shared/providers/NotificationProvider';
import { authProvider } from './authProvider';

const SESSION_ENDED_MESSAGE = 'Your session has ended, please reconnect.';

let signOutInFlight = false;

/**
 * @description Signs the user out at the provider and empties the query cache.
 * When the provider leaves the browser on the page (no end-session endpoint),
 * the follow-up session check starts a fresh sign-in.
 * @returns a sign-out function that never rejects; a failure goes to the console
 */
export const useSignOut = () => {
  const queryClient = useQueryClient();

  return useCallback(async () => {
    try {
      await authProvider.logout();
      queryClient.clear();
      await authProvider.checkAuth();
    } catch (error) {
      console.warn('[auth] Sign-out failed.', error);
    }
  }, [queryClient]);
};

/**
 * @description Signs out when `authProvider.checkError` rejects an error, which
 * it does for a 401 or 403 the session could not be saved from. Denials that arrive
 * while a sign-out is running share it, so a burst of failed reads signs out once.
 * @returns a function resolving to true when the error started or joined a sign-out;
 * its second argument marks a refusal of an already repeated request, which is final
 */
export const useSignOutIfAccessDenied = () => {
  const signOut = useSignOut();
  const notify = useNotify();

  return useCallback(
    async (error: unknown, retried = false): Promise<boolean> => {
      try {
        await authProvider.checkError(error, retried);
        return false;
      } catch {
        if (signOutInFlight) {
          return true;
        }
        signOutInFlight = true;
        notify(SESSION_ENDED_MESSAGE, { type: 'error' });
        void signOut().finally(() => {
          signOutInFlight = false;
        });
        return true;
      }
    },
    [notify, signOut],
  );
};
