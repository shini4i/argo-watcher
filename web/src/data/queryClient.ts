import { QueryClient } from '@tanstack/react-query';

/**
 * The one query cache for the UI. `<Admin>` gets this instance, so react-admin's queries and the
 * app's query hooks share it, and a react-admin refresh refetches both.
 */
export const queryClient = new QueryClient();
