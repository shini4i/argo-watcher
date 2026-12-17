import { useEffect, useState } from 'react';

/**
 * @description The current time, re-rendering the caller every second.
 * @param enabled whether to tick; while false the last value is kept
 * @returns the time in milliseconds since the epoch
 */
export const useNowTicker = (enabled: boolean): number => {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [enabled]);
  return now;
};
