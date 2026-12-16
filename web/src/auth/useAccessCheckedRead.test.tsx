import { renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useAccessCheckedRead } from './useAccessCheckedRead';

const signOutIfAccessDenied = vi.fn();
vi.mock('./useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

describe('useAccessCheckedRead', () => {
  beforeEach(() => {
    signOutIfAccessDenied.mockReset();
    signOutIfAccessDenied.mockResolvedValue(false);
  });

  it('passes a successful read through untouched', async () => {
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(() => Promise.resolve('task'))).resolves.toBe('task');
    expect(signOutIfAccessDenied).not.toHaveBeenCalled();
  });

  // A 401 or 403 must clear the stale token and sign out.
  it('hands a failed read to the access check, then rethrows it', async () => {
    const denied = Object.assign(new Error('denied'), { status: 401 });
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(() => Promise.reject(denied))).rejects.toBe(denied);
    expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied);
  });
});
