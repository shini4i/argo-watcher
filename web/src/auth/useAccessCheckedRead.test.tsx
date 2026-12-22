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
    signOutIfAccessDenied.mockResolvedValue(true);
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(() => Promise.reject(denied))).rejects.toBe(denied);
    expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied);
  });

  it('repeats a refused read once when the session survived', async () => {
    const read = vi
      .fn()
      .mockRejectedValueOnce(Object.assign(new Error('denied'), { status: 401 }))
      .mockResolvedValue('task');
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(read)).resolves.toBe('task');
    expect(read).toHaveBeenCalledTimes(2);
  });

  it('treats a second refusal as final', async () => {
    const denied = Object.assign(new Error('denied'), { status: 401 });
    const read = vi.fn().mockRejectedValue(denied);
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(read)).rejects.toBe(denied);
    expect(read).toHaveBeenCalledTimes(2);
    expect(signOutIfAccessDenied).toHaveBeenLastCalledWith(denied, true);
  });

  it('does not repeat a read that failed for another reason', async () => {
    const read = vi.fn().mockRejectedValue(Object.assign(new Error('boom'), { status: 500 }));
    const { result } = renderHook(() => useAccessCheckedRead());

    await expect(result.current(read)).rejects.toThrow('boom');
    expect(read).toHaveBeenCalledTimes(1);
  });
});
