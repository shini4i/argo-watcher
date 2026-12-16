import { useEffect } from 'react';
import { useLocation } from 'react-router-dom';
import { authProvider } from './authProvider';

/**
 * @description Runs `authProvider.checkAuth` on mount and on every move to
 * another path, so an expired session is sent to sign in as soon as the user
 * navigates. A query-string change is not a move. A rejected check means the
 * configuration could not be read, which the page's own reads report, so it is
 * only logged.
 */
export const useCheckAuthOnNavigation = () => {
  const { pathname } = useLocation();

  useEffect(() => {
    authProvider.checkAuth({}).catch(error => {
      console.warn('[auth] Session check failed.', error);
    });
  }, [pathname]);
};
