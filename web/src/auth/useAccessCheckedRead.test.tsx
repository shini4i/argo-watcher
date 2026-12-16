import { renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useAccessCheckedRead } from './useAccessCheckedRead';

const logoutIfAccessDenied = vi.fn();
vi.mock('react-admin', () => ({
  useLogoutIfAccessDenied: () => logoutIfAccessDenied,
}));

describe('useAccessCheckedRead', () => {
  beforeEach(() => {
    logoutIfAccessDenied.mockReset();
    logoutIfAccessDenied.mockResolvedValue(false);
  });

  it('passes a successful read through untouched', async () => {
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(() => Promise.resolve('task'))).resolves.toBe('task');
    expect(logoutIfAccessDenied).not.toHaveBeenCalled();
  });

  // A 401 or 403 must clear the stale token and sign out, as react-admin's own reads do.
  it('hands a failed read to the access check, then rethrows it', async () => {
    const denied = Object.assign(new Error('denied'), { status: 401 });
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(() => Promise.reject(denied))).rejects.toBe(denied);
    expect(logoutIfAccessDenied).toHaveBeenCalledWith(denied);
  });
});
