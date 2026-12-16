import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import {
  type AppToken,
  type IssueAppTokenRequest,
  issueAppToken,
  listAppTokens,
  revokeAppToken,
} from './appTokensService';

const APP_TOKENS_KEY = ['app-tokens'] as const;

interface UseAppTokens {
  tokens: AppToken[];
  loading: boolean;
  error: string | null;
  issue: (request: IssueAppTokenRequest) => Promise<AppToken>;
  revoke: (id: string) => Promise<void>;
}

const messageOf = (err: unknown, fallback: string): string =>
  err instanceof Error && err.message ? err.message : fallback;

/**
 * @description Loads the token list and exposes the two mutations, reloading after
 * each so the table shows what the server holds rather than an optimistic guess.
 * A failed reload keeps the last list on screen next to the error.
 * @returns the tokens, a loading flag, a load error message, and `issue` and
 * `revoke`. `issue` resolves to the created token, whose `secret` no later list
 * carries.
 */
export const useAppTokens = (): UseAppTokens => {
  const queryClient = useQueryClient();
  const { data, isFetching, error } = useQuery({
    queryKey: APP_TOKENS_KEY,
    queryFn: listAppTokens,
    retry: false,
    refetchOnWindowFocus: false,
  });

  // A failed reload shows as `error`, never as a rejection of the mutation.
  const reload = useCallback(
    () => queryClient.invalidateQueries({ queryKey: APP_TOKENS_KEY }),
    [queryClient],
  );

  const issue = useCallback(
    async (request: IssueAppTokenRequest) => {
      const created = await issueAppToken(request);
      await reload();
      return created;
    },
    [reload],
  );

  const revoke = useCallback(
    async (id: string) => {
      await revokeAppToken(id);
      await reload();
    },
    [reload],
  );

  return {
    tokens: data ?? [],
    loading: isFetching,
    error: error ? messageOf(error, 'Failed to load deploy tokens.') : null,
    issue,
    revoke,
  };
};
