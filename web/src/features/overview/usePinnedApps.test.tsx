import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { TestRouter, routerReady } from '../../test/TestRouter';
import { beforeEach, describe, expect, it } from 'vitest';
import {
  MAX_PINNED_APPS,
  normalizePinned,
  parsePinnedParam,
  PINNED_APPS_STORE_KEY,
  usePinnedApps,
} from './usePinnedApps';

const wrapper = (initialEntry: string) =>
  ({ children }: { children: ReactNode }) => (
    <TestRouter initialEntries={[initialEntry]}>{children}</TestRouter>
  );

describe('normalizePinned', () => {
  it('drops blanks and trims', () => {
    expect(normalizePinned([' a ', '', '   ', 'b'])).toEqual(['a', 'b']);
  });

  it('removes duplicates, keeping first-seen order', () => {
    expect(normalizePinned(['b', 'a', 'b'])).toEqual(['b', 'a']);
  });

  it('caps the list so a shared link cannot grow without bound', () => {
    const many = Array.from({ length: MAX_PINNED_APPS + 5 }, (_unused, i) => `app-${i}`);
    expect(normalizePinned(many)).toHaveLength(MAX_PINNED_APPS);
  });
});

describe('parsePinnedParam', () => {
  it('splits a comma list', () => {
    expect(parsePinnedParam('a,b,c')).toEqual(['a', 'b', 'c']);
  });

  it('treats an empty param as no pins', () => {
    expect(parsePinnedParam('')).toEqual([]);
  });
});

describe('usePinnedApps', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('starts with nothing pinned', async () => {
    const { result } = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();
    expect(result.current.pinned).toEqual([]);
  });

  it('pins and unpins an app', async () => {
    const { result } = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();

    act(() => result.current.pin('checkout'));
    expect(result.current.pinned).toEqual(['checkout']);
    expect(result.current.isPinned('checkout')).toBe(true);

    act(() => result.current.unpin('checkout'));
    expect(result.current.pinned).toEqual([]);
    expect(result.current.isPinned('checkout')).toBe(false);
  });

  it('keeps the pins across a remount', async () => {
    const first = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();
    act(() => first.result.current.pin('checkout'));
    first.unmount();

    const second = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();
    expect(second.result.current.pinned).toEqual(['checkout']);
    expect(localStorage.getItem(PINNED_APPS_STORE_KEY)).toBe('["checkout"]');
  });

  it('never pins the same app twice', async () => {
    const { result } = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();

    act(() => result.current.pin('checkout'));
    act(() => result.current.pin('checkout'));

    expect(result.current.pinned).toEqual(['checkout']);
  });

  // The link is the sharing story, so it must win over whatever this browser
  // had pinned before.
  it('adopts a ?pinned= link over the stored list', async () => {
    localStorage.setItem(PINNED_APPS_STORE_KEY, JSON.stringify(['stale']));

    const { result } = renderHook(() => usePinnedApps(), {
      wrapper: wrapper('/overview?pinned=alpha,beta'),
    });
    await routerReady();

    expect(result.current.pinned).toEqual(['alpha', 'beta']);
  });

  it('de-duplicates and caps a hostile ?pinned= link', async () => {
    const many = Array.from({ length: MAX_PINNED_APPS + 10 }, (_unused, i) => `app-${i}`).join(',');

    const { result } = renderHook(() => usePinnedApps(), {
      wrapper: wrapper(`/overview?pinned=${many},app-0,app-0`),
    });
    await routerReady();

    expect(result.current.pinned).toHaveLength(MAX_PINNED_APPS);
  });

  it('offers a share link carrying the current pins', async () => {
    const { result } = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();

    act(() => result.current.pin('checkout'));
    act(() => result.current.pin('payments'));

    expect(result.current.shareLink).toContain('pinned=checkout%2Cpayments');
  });

  it('leaves the pinned param out of the link when nothing is pinned', async () => {
    const { result } = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview') });
    await routerReady();
    expect(result.current.shareLink).not.toContain('pinned=');
  });

  it('clears the pins when a link shares an empty list', async () => {
    localStorage.setItem(PINNED_APPS_STORE_KEY, '["stale"]');

    const { result } = renderHook(() => usePinnedApps(), { wrapper: wrapper('/overview?pinned=') });
    await routerReady();

    expect(result.current.pinned).toEqual([]);
    expect(localStorage.getItem(PINNED_APPS_STORE_KEY)).toBe('[]');
  });
});
