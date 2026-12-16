import { useCallback } from 'react';
import { useSignOutIfAccessDenied } from './useSignOut';

/**
 * @description Wraps a read so a refused one ends the session: the error goes
 * to `authProvider.checkError`, which clears the stale token, and a 401 or 403
 * signs the user out.
 * @returns a function that runs a read and rethrows its failure after the check
 */
export const useAccessCheckedRead = () => {
  const signOutIfAccessDenied = useSignOutIfAccessDenied();

  return useCallback(
    async <T,>(read: () => Promise<T>): Promise<T> => {
      try {
        return await read();
      } catch (error) {
        await signOutIfAccessDenied(error);
        throw error;
      }
    },
    [signOutIfAccessDenied],
  );
};
