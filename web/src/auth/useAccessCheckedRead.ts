import { useCallback } from 'react';
import { isAccessDenied } from '../data/httpError';
import { useSignOutIfAccessDenied } from './useSignOut';

/**
 * @description Wraps a read so a 401 or 403 is checked against the session. When the
 * session survives, for example because its token was renewed, the read is repeated
 * once; a refusal that cannot be recovered from signs the user out.
 * @returns a function that runs a read and rethrows its failure after the check
 */
export const useAccessCheckedRead = () => {
  const signOutIfAccessDenied = useSignOutIfAccessDenied();

  return useCallback(
    async <T,>(read: () => Promise<T>): Promise<T> => {
      try {
        return await read();
      } catch (error) {
        const signedOut = await signOutIfAccessDenied(error);
        if (signedOut || !isAccessDenied(error)) {
          throw error;
        }
      }

      try {
        return await read();
      } catch (error) {
        await signOutIfAccessDenied(error, true);
        throw error;
      }
    },
    [signOutIfAccessDenied],
  );
};
