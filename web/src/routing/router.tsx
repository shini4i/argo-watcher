import {
  Outlet,
  createRootRoute,
  createRoute,
  createRouter,
  redirect,
  type RouterHistory,
} from '@tanstack/react-router';
import { CheckAuthOnNavigation } from '../auth/useCheckAuthOnNavigation';
import { AppTokensPage } from '../features/appTokens/AppTokensPage';
import { OverviewPage } from '../features/overview/OverviewPage';
import { HistoryTasksList } from '../features/tasks/HistoryTasksList';
import { RecentTasksList } from '../features/tasks/RecentTasksList';
import { TaskShow } from '../features/tasks/show/TaskShow';
import { AppLayout } from '../layout/AppLayout';
import { NotFoundPage, PageErrorPage } from '../layout/components/PageMessage';
import {
  parseSearch,
  stringifySearch,
  validateHistorySearch,
  validateOverviewSearch,
  validateRecentSearch,
} from './search';

const rootRoute = createRootRoute({
  component: () => (
    <>
      <CheckAuthOnNavigation />
      <AppLayout>
        <Outlet />
      </AppLayout>
    </>
  ),
  notFoundComponent: NotFoundPage,
});

const indexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  beforeLoad: () => {
    throw redirect({ to: '/tasks', replace: true });
  },
});

const recentRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/tasks',
  validateSearch: validateRecentSearch,
  component: RecentTasksList,
});

const historyRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/history',
  validateSearch: validateHistorySearch,
  component: HistoryTasksList,
});

const overviewRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/overview',
  validateSearch: validateOverviewSearch,
  component: OverviewPage,
});

const taskRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/task/$id',
  component: TaskShow,
});

const appTokensRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/app-tokens',
  component: AppTokensPage,
});

// Each route is its own constant: written inline here, their types collapse to `any`
// and links lose their checks.
const routeTree = rootRoute.addChildren([
  indexRoute,
  recentRoute,
  historyRoute,
  overviewRoute,
  taskRoute,
  appTokensRoute,
]);

/**
 * @description Builds the app's router. It reads the current URL at once, so
 * create it only after a sign-in callback has been taken off the URL.
 * @param history where locations live; defaults to the browser's own history
 */
export const createAppRouter = (history?: RouterHistory) =>
  createRouter({
    routeTree,
    history,
    parseSearch,
    stringifySearch,
    defaultErrorComponent: PageErrorPage,
    // Back returns to the row the reader left. Without this the router scrolls to the top instead.
    scrollRestoration: true,
  });

export type AppRouter = ReturnType<typeof createAppRouter>;

declare module '@tanstack/react-router' {
  interface Register {
    router: AppRouter;
  }
}
