import { useCallback, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { safeGetItem, safeRemoveItem, safeSetItem } from '../utils/storage';

export interface FilterFieldSchema<V> {
  /** Receives null when the param is absent from the URL. */
  readonly fromUrl: (raw: string | null) => V;
  /** Serialises a typed value to a URL search param, or null to drop the param. */
  readonly toUrl: (value: V) => string | null;
  /** Projects the value into the list filter (key may differ). */
  readonly toFilter?: (value: V) => unknown;
  /** Optional override for the URL key (defaults to the schema key). */
  readonly urlKey?: string;
  /** Optional override for the filter key (defaults to the schema key). */
  readonly filterKey?: string;
  /** When true, persist values for this key under `${storageKey}.${storageField}`. */
  readonly storage?: boolean;
  /** Optional override for the localStorage field name (defaults to the schema key). */
  readonly storageField?: string;
}

export type FilterStateSchema<T> = {
  readonly [K in keyof T]: FilterFieldSchema<T[K]>;
};

interface FilterStateOptions<T> {
  readonly storageKey: string;
  readonly schema: FilterStateSchema<T>;
  readonly defaults: T;
}

export interface FilterStateController<T> {
  readonly values: T;
  readonly applied: T;
  /** `applied` projected through the schema: the filter to read the list under. */
  readonly filter: Record<string, unknown>;
  readonly isDirty: boolean;
  readonly setValue: <K extends keyof T>(key: K, value: T[K]) => void;
  readonly setMany: (next: Partial<T>) => void;
  readonly reset: () => void;
  /**
   * Mirrors values into the URL and localStorage, and makes them `applied`.
   * Pass `override` to commit a specific snapshot (useful when you've just
   * called setValue/setMany and don't want to wait for state to flush).
   */
  readonly apply: (override?: T) => void;
}

const safeParse = <V>(field: FilterFieldSchema<V>, raw: string | null, fallback: V): V => {
  try {
    return field.fromUrl(raw);
  } catch {
    return fallback;
  }
};

const readStorageValue = <V>(
  storageKey: string,
  field: FilterFieldSchema<V>,
  schemaKey: string,
  fallback: V,
): V => {
  if (!field.storage) {
    return fallback;
  }
  const path = `${storageKey}.${field.storageField ?? schemaKey}`;
  const raw = safeGetItem(path);
  if (raw === null) {
    return fallback;
  }
  return safeParse(field, raw, fallback);
};

const writeStorageValue = <V>(
  storageKey: string,
  field: FilterFieldSchema<V>,
  schemaKey: string,
  value: V,
): void => {
  if (!field.storage) {
    return;
  }
  const path = `${storageKey}.${field.storageField ?? schemaKey}`;
  const serialised = field.toUrl(value);
  if (serialised === null || serialised === '') {
    safeRemoveItem(path);
  } else {
    safeSetItem(path, serialised);
  }
};

const buildFilter = <T>(schema: FilterStateSchema<T>, values: T): Record<string, unknown> => {
  const next: Record<string, unknown> = {};
  (Object.keys(schema) as Array<keyof T>).forEach(schemaKey => {
    const field = schema[schemaKey];
    const filterKey = field.filterKey ?? (schemaKey as string);
    const value = values[schemaKey];
    const projected = field.toFilter ? field.toFilter(value) : value;
    if (projected === undefined || projected === null || projected === '') {
      delete next[filterKey];
    } else {
      next[filterKey] = projected;
    }
  });
  return next;
};

const valuesEqual = <T>(a: T, b: T): boolean => {
  if (Object.is(a, b)) return true;
  if (typeof a !== 'object' || a === null || typeof b !== 'object' || b === null) return false;
  const aRecord = a as Record<string, unknown>;
  const bRecord = b as Record<string, unknown>;
  const keys = new Set([...Object.keys(aRecord), ...Object.keys(bRecord)]);
  for (const key of keys) {
    if (!Object.is(aRecord[key], bRecord[key])) return false;
  }
  return true;
};

/**
 * @description Single owner of URL ⇄ localStorage reconciliation for a list toolbar.
 *
 * On mount: URL params win, then localStorage, then defaults. `filter` is the
 * applied values projected through the schema, and follows a schema change.
 *
 * `setValue` / `setMany` update local state only — call `apply()` to mirror
 * pending values into the URL and storage. `applied` reflects
 * the values currently mirrored, so `isDirty` distinguishes pending edits.
 */
export const useFilterState = <T extends object>(
  options: FilterStateOptions<T>,
): FilterStateController<T> => {
  const { storageKey, schema, defaults } = options;
  const [searchParams, setSearchParams] = useSearchParams();

  const initial = useMemo(() => {
    const next = { ...defaults };
    (Object.keys(schema) as Array<keyof T>).forEach(key => {
      const field = schema[key];
      const urlKey = field.urlKey ?? (key as string);
      const fromUrl = searchParams.get(urlKey);
      if (fromUrl !== null) {
        next[key] = safeParse(field, fromUrl, defaults[key]);
        return;
      }
      next[key] = readStorageValue(storageKey, field, key as string, defaults[key]);
    });
    return next;
    // We deliberately compute initial state once on mount.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const [values, setValues] = useState<T>(initial);
  const [applied, setApplied] = useState<T>(initial);

  const setValue = useCallback(<K extends keyof T>(key: K, value: T[K]) => {
    setValues(prev => ({ ...prev, [key]: value }));
  }, []);

  const setMany = useCallback((next: Partial<T>) => {
    setValues(prev => ({ ...prev, ...next }));
  }, []);

  const reset = useCallback(() => {
    setValues(defaults);
  }, [defaults]);

  const apply = useCallback(
    (override?: T) => {
      const target = override ?? values;

      const params = new URLSearchParams(searchParams);
      (Object.keys(schema) as Array<keyof T>).forEach(key => {
        const field = schema[key];
        const urlKey = field.urlKey ?? (key as string);
        const serialised = field.toUrl(target[key]);
        if (serialised === null || serialised === '') {
          params.delete(urlKey);
        } else {
          params.set(urlKey, serialised);
        }
      });
      setSearchParams(params, { replace: true });

      (Object.keys(schema) as Array<keyof T>).forEach(key => {
        const field = schema[key];
        writeStorageValue(storageKey, field, key as string, target[key]);
      });

      if (override) {
        setValues(target);
      }
      setApplied(target);
    },
    [schema, storageKey, values, searchParams, setSearchParams],
  );

  const isDirty = useMemo(() => !valuesEqual(values, applied), [values, applied]);
  const filter = useMemo(() => buildFilter(schema, applied), [schema, applied]);

  return { values, applied, filter, isDirty, setValue, setMany, reset, apply };
};
