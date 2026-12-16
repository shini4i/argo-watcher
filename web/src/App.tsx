import { QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider } from '@tanstack/react-router';
import { queryClient } from './data/queryClient';
import type { AppRouter } from './routing/router';

/** The signed-in app: every page, under the shared query cache. */
export const App = ({ router }: { readonly router: AppRouter }) => (
  <QueryClientProvider client={queryClient}>
    <RouterProvider router={router} />
  </QueryClientProvider>
);
