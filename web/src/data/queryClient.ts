import { QueryClient } from '@tanstack/react-query';

/**
 * The one query cache for the UI. `<Admin>` gets this instance too, so every
 * query in the UI shares one cache.
 */
export const queryClient = new QueryClient();
