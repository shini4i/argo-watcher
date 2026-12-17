import { useEffect } from 'react';
import { useLocation } from '@tanstack/react-router';
import { authProvider } from './authProvider';

/**
 * @description Runs `authProvider.checkAuth` on mount and on every move to
 * another path, so an expired session is sent to sign in as soon as the user
 * navigates. A query-string change is not a move. A rejected check means the
 * configuration could not be read, which the page's own reads report, so it is
 * only logged.
 */
export const useCheckAuthOnNavigation = () => {
  const pathname = useLocation({ select: location => location.pathname });

  useEffect(() => {
    authProvider.checkAuth().catch(error => {
      console.warn('[auth] Session check failed.', error);
    });
  }, [pathname]);
};

/**
 * @description Renders nothing; runs `useCheckAuthOnNavigation`. Mount it beside
 * the app rather than calling the hook in the app's root, so a location change
 * re-renders only this component.
 */
export const CheckAuthOnNavigation = () => {
  useCheckAuthOnNavigation();
  return null;
};
