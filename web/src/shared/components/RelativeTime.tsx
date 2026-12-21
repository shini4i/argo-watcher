import { useNowTicker } from '../hooks/useNowTicker';
import { formatRelativeTime } from '../utils/time';

interface RelativeTimeProps {
  /** The instant, in Unix seconds. */
  readonly value: number;
}

/**
 * @description "<duration> ago" text that re-renders itself every second, so it
 * stays current when the surrounding data, and so its parent, does not change.
 */
export const RelativeTime = ({ value }: RelativeTimeProps) => {
  useNowTicker(true);
  return <>{formatRelativeTime(value)}</>;
};
