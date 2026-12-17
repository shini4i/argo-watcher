import { useEffect, useState } from 'react';
import { getBrowserWindow } from '../utils';

/**
 * @description The current time, re-rendering the caller as it advances.
 * @param enabled whether to tick; while false the last value is kept
 * @param intervalMs how often to advance
 * @returns the time in milliseconds since the epoch
 */
export const useNowTicker = (enabled: boolean, intervalMs: number = 1000) => {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    const browserWindow = getBrowserWindow();
    if (!browserWindow) {
      return undefined;
    }
    const id = browserWindow.setInterval(() => setNow(Date.now()), intervalMs);
    return () => browserWindow.clearInterval(id);
  }, [enabled, intervalMs]);
  return now;
};
