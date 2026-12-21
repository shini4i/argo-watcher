import { useNowTicker } from '../hooks/useNowTicker';
import { formatRelativeTime } from '../utils/time';

/** The text changes at most once a minute, so a label lags by at most this much. */
const REFRESH_MS = 10_000;

interface RelativeTimeProps {
  /** The instant, in Unix seconds. */
  readonly value: number;
}

/**
 * @description "<duration> ago" text that re-renders itself every ten seconds, so
 * it stays current when the surrounding data, and so its parent, does not change.
 */
export const RelativeTime = ({ value }: RelativeTimeProps) => {
  useNowTicker(true, REFRESH_MS);
  return <>{formatRelativeTime(value)}</>;
};
