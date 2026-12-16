import { useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import { safeGetItem, safeRemoveItem, safeSetItem } from '../utils/storage';

/** Earlier releases stored preferences through react-admin's store, which prefixes every key. */
const LEGACY_PREFIX = 'RaStore.';

const listeners = new Map<string, Set<() => void>>();
let listeningToOtherTabs = false;

/** Re-reads a key another tab changed; the browser fires `storage` only in the other tabs. */
const listenToOtherTabs = () => {
  if (listeningToOtherTabs || typeof window === 'undefined') {
    return;
  }
  listeningToOtherTabs = true;
  window.addEventListener('storage', event => {
    if (event.key) {
      listeners.get(event.key)?.forEach(listener => listener());
    }
  });
};

const subscribe = (key: string, listener: () => void) => {
  listenToOtherTabs();
  const keyListeners = listeners.get(key) ?? new Set<() => void>();
  keyListeners.add(listener);
  listeners.set(key, keyListeners);
  return () => {
    keyListeners.delete(listener);
  };
};

/** Reads `key`, first moving a value an earlier release left under the legacy prefix. */
const readRaw = (key: string): string | null => {
  const legacyKey = `${LEGACY_PREFIX}${key}`;
  const legacy = safeGetItem(legacyKey);
  if (legacy !== null) {
    if (safeGetItem(key) === null) {
      safeSetItem(key, legacy);
    }
    // Removed only once the copy landed: a refused write must not lose the value.
    if (safeGetItem(key) === null) {
      return legacy;
    }
    safeRemoveItem(legacyKey);
  }
  return safeGetItem(key);
};

const parse = <T,>(raw: string | null, fallback: T): T => {
  if (raw === null) {
    return fallback;
  }
  try {
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
};

/**
 * @description A preference kept in localStorage as JSON, shared live by every
 * hook reading the same key, in this tab and others. A value an earlier release stored under
 * `RaStore.<key>` is moved to `<key>` on first read. A browser that refuses
 * storage runs on the in-memory replacement installed by `storageShim`.
 * @param key full storage key
 * @param initial value used while nothing (or nothing parseable) is stored
 * @returns the current value and a setter taking a value or an updater function
 */
export const useStoredState = <T,>(key: string, initial: T) => {
  // Only the first render's initial value counts, so a fresh `[]` literal per render is harmless.
  const [fallback] = useState(initial);

  const subscribeToKey = useCallback((listener: () => void) => subscribe(key, listener), [key]);
  const raw = useSyncExternalStore(subscribeToKey, () => readRaw(key));
  const value = useMemo(() => parse(raw, fallback), [raw, fallback]);

  const setValue = useCallback(
    (next: T | ((current: T) => T)) => {
      const current = parse(readRaw(key), fallback);
      const resolved = typeof next === 'function' ? (next as (current: T) => T)(current) : next;
      safeSetItem(key, JSON.stringify(resolved));
      listeners.get(key)?.forEach(listener => listener());
    },
    [key, fallback],
  );

  return [value, setValue] as const;
};
