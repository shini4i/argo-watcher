import { act } from '@testing-library/react';
import {
  Outlet,
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  type RouteComponent,
} from '@tanstack/react-router';
import { createContext, useContext, useState, type ReactNode } from 'react';
import {
  parseSearch,
  stringifySearch,
  validateHistorySearch,
  validateOverviewSearch,
  validateRecentSearch,
} from '../routing/search';

const VALIDATORS = {
  '/': undefined,
  '/tasks': validateRecentSearch,
  '/history': validateHistorySearch,
  '/overview': validateOverviewSearch,
  '/task/$id': undefined,
  '/app-tokens': undefined,
};

type Path = keyof typeof VALIDATORS;

interface TestRouterProps {
  /** The history to start from; the last entry is the current one unless `initialIndex` says so. */
  readonly initialEntries?: string[];
  readonly initialIndex?: number;
  /** Rendered at every location. */
  readonly children?: ReactNode;
  /** Rendered only at their own route. */
  readonly pages?: Partial<Record<Path, RouteComponent>>;
}

const Children = createContext<ReactNode>(null);

const Root = () => (
  <>
    {useContext(Children)}
    <Outlet />
  </>
);

const createTestRouter = ({ initialEntries = ['/tasks'], initialIndex, pages = {} }: TestRouterProps) => {
  const rootRoute = createRootRoute({ component: Root, notFoundComponent: () => null });
  const paths = Object.keys(VALIDATORS) as Path[];
  return createRouter({
    routeTree: rootRoute.addChildren(
      paths.map(path =>
        createRoute({
          getParentRoute: () => rootRoute,
          path,
          validateSearch: VALIDATORS[path],
          component: pages[path] ?? (() => null),
        }),
      ),
    ),
    history: createMemoryHistory({ initialEntries, initialIndex }),
    parseSearch,
    stringifySearch,
  });
};

/**
 * @description Puts components on an in-memory router that has the app's paths
 * and search validation but none of its pages, layout or session checks.
 */
export const TestRouter = (props: TestRouterProps) => {
  const [router] = useState(() => createTestRouter(props));
  return (
    <Children.Provider value={props.children}>
      <RouterProvider router={router as never} />
    </Children.Provider>
  );
};

/** Await after `render`: the router shows its first page one tick after mounting. */
export const routerReady = () => act(async () => {});
