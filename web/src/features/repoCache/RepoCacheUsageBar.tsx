import { LinearProgress, Skeleton, Stack, Typography } from '@mui/material';
import { useEffect, useState } from 'react';
import { getRepoCacheUsage, type RepoCacheUsage } from './repoCacheService';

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

type UsageState = { status: 'loading' } | { status: 'error' } | { status: 'ready'; usage: RepoCacheUsage };

interface RepoCacheUsageBarProps {
  /** Changing it reads the usage again, such as after a purge. */
  refreshKey: number;
}

/**
 * Shows how full the cache volume is on the replica that answers.
 * The percentage is used / (used + available), as `df` computes it: root-reserved blocks,
 * which argo-watcher can never write, must not hide a full disk.
 * @param props.refreshKey Changing it reads the usage again.
 */
export const RepoCacheUsageBar = ({ refreshKey }: RepoCacheUsageBarProps) => {
  const [state, setState] = useState<UsageState>({ status: 'loading' });

  useEffect(() => {
    let cancelled = false;
    getRepoCacheUsage()
      .then(usage => {
        if (!cancelled) {
          setState({ status: 'ready', usage });
        }
      })
      .catch(() => {
        if (!cancelled) {
          setState({ status: 'error' });
        }
      });
    return () => {
      cancelled = true;
    };
  }, [refreshKey]);

  if (state.status === 'loading') {
    return <Skeleton variant="rounded" height={44} />;
  }

  if (state.status === 'error') {
    return (
      <Typography variant="body2" sx={{ color: 'text.secondary' }}>
        Volume usage is unavailable.
      </Typography>
    );
  }

  const { used_bytes: used, available_bytes: available, total_bytes: total, repos } = state.usage;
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
        aria-label="Repository cache volume usage"
        sx={{ height: 8, borderRadius: 1 }}
      />
      <Typography variant="caption" sx={{ color: 'text.secondary' }}>
        {`${formatBytes(available)} free · ${repos} cached ${repos === 1 ? 'repository' : 'repositories'} on this replica`}
      </Typography>
    </Stack>
  );
};
