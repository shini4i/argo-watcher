import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useStoredState } from './useStoredState';

describe('useStoredState', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('starts from the initial value when nothing is stored', () => {
    const { result } = renderHook(() => useStoredState('demo', 'initial'));
    expect(result.current[0]).toBe('initial');
  });

  it('persists a value as JSON under its key', () => {
    const { result } = renderHook(() => useStoredState<string[]>('demo', []));

    act(() => result.current[1](['a']));

    expect(result.current[0]).toEqual(['a']);
    expect(localStorage.getItem('demo')).toBe('["a"]');
  });

  it('passes the current value to an updater function', () => {
    localStorage.setItem('demo', '["a"]');
    const { result } = renderHook(() => useStoredState<string[]>('demo', []));

    act(() => result.current[1](current => [...current, 'b']));

    expect(result.current[0]).toEqual(['a', 'b']);
  });

  it('falls back to the initial value when the stored text is not JSON', () => {
    localStorage.setItem('demo', '{broken');
    const { result } = renderHook(() => useStoredState('demo', 'initial'));
    expect(result.current[0]).toBe('initial');
  });

  // Two components on one key must agree, as the overview's pins and its share link do.
  it('updates every hook reading the same key', async () => {
    const first = renderHook(() => useStoredState('demo', 'initial'));
    const second = renderHook(() => useStoredState('demo', 'initial'));

    act(() => first.result.current[1]('changed'));

    await waitFor(() => expect(second.result.current[0]).toBe('changed'));
  });

  it('picks up a change another tab made to the same key', async () => {
    const { result } = renderHook(() => useStoredState('demo', 'initial'));

    localStorage.setItem('demo', '"from another tab"');
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', { key: 'demo' }));
    });

    await waitFor(() => expect(result.current[0]).toBe('from another tab'));
  });

  // Earlier releases kept preferences in react-admin's store, which prefixes every key.
  it('adopts a value an earlier release stored under the RaStore prefix', () => {
    localStorage.setItem('RaStore.demo', '"legacy"');

    const { result } = renderHook(() => useStoredState('demo', 'initial'));

    expect(result.current[0]).toBe('legacy');
    expect(localStorage.getItem('demo')).toBe('"legacy"');
    expect(localStorage.getItem('RaStore.demo')).toBeNull();
  });

  // A full quota drops the write; deleting the legacy key then would lose the value for good.
  it('keeps the legacy value when it cannot be copied to the current key', () => {
    localStorage.setItem('RaStore.demo', '"legacy"');
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });

    const { result } = renderHook(() => useStoredState('demo', 'initial'));
    setItem.mockRestore();

    expect(result.current[0]).toBe('legacy');
    expect(localStorage.getItem('RaStore.demo')).toBe('"legacy"');
  });

  it('prefers the current key over a leftover legacy one', () => {
    localStorage.setItem('demo', '"current"');
    localStorage.setItem('RaStore.demo', '"legacy"');

    const { result } = renderHook(() => useStoredState('demo', 'initial'));

    expect(result.current[0]).toBe('current');
  });
});
