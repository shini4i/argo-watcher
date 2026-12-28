import { LinearProgress, Stack, Typography } from '@mui/material';
import type { RepoCacheUsage } from './repoCacheService';

const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];

/**
 * Formats a byte count in binary units, the ones Kubernetes volume sizes use.
 * @param bytes A non-negative byte count.
 * @returns One decimal below 10 of a unit, a whole number above, such as "9.8 GiB" or "200 MiB".
 */
export const formatBytes = (bytes: number): string => {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  if (unit === 0) {
    return `${value} B`;
  }
  return `${value < 10 ? value.toFixed(1) : Math.round(value)} ${UNITS[unit]}`;
};

/** Bar colour for a usage percentage: warning from 75%, error from 90%. */
const barColor = (percent: number): 'primary' | 'warning' | 'error' => {
  if (percent >= 90) {
    return 'error';
  }
  if (percent >= 75) {
    return 'warning';
  }
  return 'primary';
};

interface RepoCacheUsageBarProps {
  /** Null when the replica could not read its volume. */
  usage: RepoCacheUsage | null;
  /** Accessible name of the bar. */
  label: string;
}

/** Shows how full the cache volume of one replica is. */
export const RepoCacheUsageBar = ({ usage, label }: RepoCacheUsageBarProps) => {
  if (!usage) {
    return (
      <Typography variant="body2" sx={{ color: 'text.secondary' }}>
        Volume usage is unavailable.
      </Typography>
    );
  }

  const { used_bytes: used, available_bytes: available, total_bytes: total, repos } = usage;
  // As `df` computes it: root-reserved blocks, which argo-watcher can never write, must not
  // hide a full disk.
  const writable = used + available;
  const percent = writable > 0 ? Math.round((used / writable) * 100) : 0;

  return (
    <Stack spacing={0.75}>
      <Stack direction="row" sx={{ justifyContent: 'space-between', alignItems: 'baseline' }}>
        <Typography variant="body2">{`${formatBytes(used)} used of ${formatBytes(total)}`}</Typography>
        <Typography variant="body2" sx={{ color: 'text.secondary', fontVariantNumeric: 'tabular-nums' }}>
          {`${percent}%`}
        </Typography>
      </Stack>
      <LinearProgress
        variant="determinate"
        value={percent}
        color={barColor(percent)}
        aria-label={label}
        sx={{ height: 8, borderRadius: 1 }}
      />
      <Typography variant="caption" sx={{ color: 'text.secondary' }}>
        {`${formatBytes(available)} free · ${repos} cached ${repos === 1 ? 'repository' : 'repositories'}`}
      </Typography>
    </Stack>
  );
};
