import { useEffect, useState } from 'react';

/**
 * @description The current time, re-rendering the caller on every tick.
 * @param enabled whether to tick; while false the last value is kept
 * @param intervalMs how often to tick, in milliseconds; defaults to one second
 * @returns the time in milliseconds since the epoch
 */
export const useNowTicker = (enabled: boolean, intervalMs = 1000): number => {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    const id = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(id);
  }, [enabled, intervalMs]);
  return now;
};
