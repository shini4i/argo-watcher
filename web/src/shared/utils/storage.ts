import { InMemoryWebStorage } from 'oidc-client-ts';
import { getBrowserWindow } from './browser';

// A browser with site data blocked throws SecurityError on any localStorage
// access — the property, not just the method — and a full quota throws
// QuotaExceededError on write. Every read falls back and every write is
// dropped, so a restricted browser loses only what the app remembered.

const memoryStorage: Storage = new InMemoryWebStorage();

/**
 * @description The browser's localStorage, or an in-memory stand-in when the
 * browser refuses it. The stand-in lasts until the page is left.
 * @returns a storage that is always safe to obtain; its methods may still throw
 */
export const getLocalStorage = (): Storage => {
  try {
    return getBrowserWindow()?.localStorage ?? memoryStorage;
  } catch {
    return memoryStorage;
  }
};

/**
 * @description Reads a localStorage value without letting a restricted browser
 * break the caller.
 * @param key full storage key
 * @returns the stored string, or null when absent or unreadable
 */
export const safeGetItem = (key: string): string | null => {
  try {
    return getLocalStorage().getItem(key) ?? null;
  } catch {
    return null;
  }
};

/**
 * @description Stores a value, doing nothing when the browser refuses.
 * @param key full storage key
 * @param value string to store
 */
export const safeSetItem = (key: string, value: string): void => {
  try {
    getLocalStorage().setItem(key, value);
  } catch {
    // Ignore — same restricted-storage rationale as safeGetItem.
  }
};

/**
 * @description Forgets a stored value, doing nothing when the browser refuses.
 * @param key full storage key
 */
export const safeRemoveItem = (key: string): void => {
  try {
    getLocalStorage().removeItem(key);
  } catch {
    // Ignore — same restricted-storage rationale as safeGetItem.
  }
};
