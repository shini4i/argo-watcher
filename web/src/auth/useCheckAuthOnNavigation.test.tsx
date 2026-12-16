import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { MemoryRouter, useNavigate } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useCheckAuthOnNavigation } from './useCheckAuthOnNavigation';

const { checkAuth } = vi.hoisted(() => ({ checkAuth: vi.fn() }));
vi.mock('./authProvider', () => ({ authProvider: { checkAuth } }));

/** Renders the hook at `path` and returns a `navigate` for moving on from there. */
const renderAt = (path: string) => {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[path]}>{children}</MemoryRouter>
  );
  const { result } = renderHook(
    () => {
      useCheckAuthOnNavigation();
      return useNavigate();
    },
    { wrapper },
  );
  return (to: string) => result.current(to);
};

describe('useCheckAuthOnNavigation', () => {
  beforeEach(() => {
    checkAuth.mockReset();
    checkAuth.mockResolvedValue(undefined);
  });

  it('checks the session on the first page', () => {
    renderAt('/tasks');
    expect(checkAuth).toHaveBeenCalledTimes(1);
  });

  // An expired session must send the user to sign in as soon as they move, not on their next read.
  it('checks the session again on every move to another page', () => {
    const navigate = renderAt('/tasks');

    act(() => navigate('/task/abc'));
    act(() => navigate('/history'));

    expect(checkAuth).toHaveBeenCalledTimes(3);
  });

  // Filters and paging live in the query string and change on every keystroke.
  it('does not check again when only the query string changes', () => {
    const navigate = renderAt('/tasks');

    act(() => navigate('/tasks?app=demo'));

    expect(checkAuth).toHaveBeenCalledTimes(1);
  });

  // A failed check means an unreachable backend, which the page's own reads report.
  it('keeps a failed check to the console', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    checkAuth.mockRejectedValue(new Error('unreachable'));

    renderAt('/tasks');

    await vi.waitFor(() => expect(warn).toHaveBeenCalled());
    warn.mockRestore();
  });
});
