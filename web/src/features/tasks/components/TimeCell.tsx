import { Typography } from '@mui/material';
import { useTimezone } from '../../../shared/providers/TimezoneProvider';
import { RelativeTime } from '../../../shared/components/RelativeTime';
import { tokens } from '../../../theme/tokens';
import { EmptyCell } from './EmptyCell';

export type TimeCellMode = 'date' | 'relative';

interface TimeCellProps {
  readonly ts?: number | null;
  readonly mode: TimeCellMode;
}

const FULL_FORMAT: Intl.DateTimeFormatOptions = {
  day: '2-digit',
  month: 'short',
  year: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
};

/**
 * `mode="date"` shows the full date (the Created column); `mode="relative"`
 * shows a live "<duration> ago" (the Updated column). A missing `ts` shows "—".
 */
export const TimeCell = ({ ts, mode }: TimeCellProps) => {
  const { formatDate } = useTimezone();
  if (ts == null) {
    return <EmptyCell />;
  }

  if (mode === 'relative') {
    return (
      <Typography
        variant="body2"
        sx={{ fontSize: 13, color: 'text.secondary', fontFamily: tokens.fontMono, fontVariantNumeric: 'tabular-nums' }}
      >
        <RelativeTime value={ts} />
      </Typography>
    );
  }

  return (
    <Typography
      variant="body2"
      sx={{ fontSize: 13, lineHeight: 1.2, fontVariantNumeric: 'tabular-nums' }}
    >
      {formatDate(ts, FULL_FORMAT)}
    </Typography>
  );
};
