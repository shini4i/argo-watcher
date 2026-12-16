import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';

/**
 * @description Builds a fresh QueryClient and a provider component around it,
 * so each test starts with an empty cache. The client keeps the library
 * defaults: a hook under test must set its own retry and refetch options.
 * @returns the client, for cache assertions, and a `wrapper` for render calls
 */
export const createQueryClientWrapper = () => {
  const queryClient = new QueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
  return { queryClient, wrapper };
};
