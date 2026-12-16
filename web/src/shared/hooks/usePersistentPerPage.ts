import { safeGetItem, safeSetItem } from '../utils';

/**
 * @description Reads a list's stored page size.
 * @param storageKey localStorage key the size lives under
 * @param fallback size used when nothing usable is stored or storage is blocked
 * @returns the stored size, or `fallback`
 */
export const readPersistentPerPage = (storageKey: string, fallback: number): number => {
  const raw = safeGetItem(storageKey);
  const parsed = raw ? Number.parseInt(raw, 10) : Number.NaN;

  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
};

/**
 * @description Stores a list's page size. Blocked storage keeps it for this visit only.
 * @param storageKey localStorage key the size lives under
 * @param value the page size
 */
export const writePersistentPerPage = (storageKey: string, value: number): void => {
  safeSetItem(storageKey, String(value));
};
