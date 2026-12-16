import { useCallback } from 'react';
import { useLogoutIfAccessDenied } from 'react-admin';

/**
 * @description Wraps a read so a refused one is handled the way react-admin's own
 * reads are: the error goes to `authProvider.checkError`, which clears the stale
 * token and signs out on a 401 or 403.
 * @returns a function that runs a read and rethrows its failure after the check
 */
export const useAccessCheckedRead = () => {
  const logoutIfAccessDenied = useLogoutIfAccessDenied();

  return useCallback(
    async <T,>(read: () => Promise<T>): Promise<T> => {
      try {
        return await read();
      } catch (error) {
        await logoutIfAccessDenied(error);
        throw error;
      }
    },
    [logoutIfAccessDenied],
  );
};
