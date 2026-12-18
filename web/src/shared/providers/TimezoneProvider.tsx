import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from 'react';
import { DEFAULT_DATE_FORMAT, formatDateTime } from '../utils/time';
import { safeGetItem, safeSetItem } from '../utils/storage';

export type TimezoneMode = 'local' | 'utc';

interface TimezoneContextValue {
  timezone: TimezoneMode;
  setTimezone: (mode: TimezoneMode) => void;
  /** Formats with exactly the given fields, or DEFAULT_DATE_FORMAT when none are given. */
  formatDate: (value: Parameters<typeof formatDateTime>[0], options?: Intl.DateTimeFormatOptions) => string;
}

const STORAGE_KEY = 'argo-watcher:timezone';

const TimezoneContext = createContext<TimezoneContextValue | undefined>(undefined);

const readInitialTimezone = (): TimezoneMode => {
  const stored = safeGetItem(STORAGE_KEY);
  if (stored === 'local' || stored === 'utc') {
    return stored;
  }
  return 'utc';
};

export const TimezoneProvider = ({ children }: { children: ReactNode }) => {
  const [timezone, setTimezone] = useState<TimezoneMode>(() => readInitialTimezone());

  const persistTimezone = useCallback((mode: TimezoneMode) => {
    setTimezone(mode);
    safeSetItem(STORAGE_KEY, mode);
  }, []);

  const formatDate = useCallback(
    (value: Parameters<typeof formatDateTime>[0], options: Intl.DateTimeFormatOptions = DEFAULT_DATE_FORMAT) => {
      const finalOptions = timezone === 'utc' ? { ...options, timeZone: 'UTC' } : options;
      return formatDateTime(value, undefined, finalOptions);
    },
    [timezone],
  );

  const value = useMemo(
    () => ({
      timezone,
      setTimezone: persistTimezone,
      formatDate,
    }),
    [timezone, persistTimezone, formatDate],
  );

  return <TimezoneContext.Provider value={value}>{children}</TimezoneContext.Provider>;
};

/** Unlike the other context hooks, falls back to UTC outside its provider rather than throwing. */
export const useTimezone = () => {
  const context = useContext(TimezoneContext);
  if (!context) {
    return {
      timezone: 'utc' as TimezoneMode,
      setTimezone: () => {
        if (import.meta.env.DEV) {
          console.warn('useTimezone fallback: provider missing; defaulting to UTC.');
        }
      },
      formatDate: (value: Parameters<typeof formatDateTime>[0], options: Intl.DateTimeFormatOptions = DEFAULT_DATE_FORMAT) =>
        formatDateTime(value, undefined, { ...options, timeZone: 'UTC' }),
    } satisfies TimezoneContextValue;
  }
  return context;
};
