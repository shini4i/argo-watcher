import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { TestRouter, routerReady } from '../test/TestRouter';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useCheckAuthOnNavigation } from './useCheckAuthOnNavigation';

const { checkAuth } = vi.hoisted(() => ({ checkAuth: vi.fn() }));
vi.mock('./authProvider', () => ({ authProvider: { checkAuth } }));

/** Renders the hook at `path` and returns a `navigate` for moving on from there. */
const renderAt = async (path: string) => {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <TestRouter initialEntries={[path]}>{children}</TestRouter>
  );
  const { result } = renderHook(
    () => {
      useCheckAuthOnNavigation();
      return useNavigate();
    },
    { wrapper },
  );
  await routerReady();
  return (href: string) => result.current({ href });
};

describe('useCheckAuthOnNavigation', () => {
  beforeEach(() => {
    checkAuth.mockReset();
    checkAuth.mockResolvedValue(undefined);
  });

  it('checks the session on the first page', async () => {
    await renderAt('/tasks');
    expect(checkAuth).toHaveBeenCalledTimes(1);
  });

  // An expired session must send the user to sign in as soon as they move, not on their next read.
  it('checks the session again on every move to another page', async () => {
    const navigate = await renderAt('/tasks');

    await act(() => navigate('/task/abc'));
    await act(() => navigate('/history'));

    expect(checkAuth).toHaveBeenCalledTimes(3);
  });

  // Filters and paging live in the query string and change on every keystroke.
  it('does not check again when only the query string changes', async () => {
    const navigate = await renderAt('/tasks');

    await act(() => navigate('/tasks?app=demo'));

    expect(checkAuth).toHaveBeenCalledTimes(1);
  });

  // A failed check means an unreachable backend, which the page's own reads report.
  it('keeps a failed check to the console', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    checkAuth.mockRejectedValue(new Error('unreachable'));

    await renderAt('/tasks');

    await vi.waitFor(() => expect(warn).toHaveBeenCalled());
    warn.mockRestore();
  });
});
