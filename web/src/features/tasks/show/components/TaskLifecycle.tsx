import type { ReactNode } from 'react';
import { Box, Stack, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { tokens } from '../../../../theme/tokens';
import { StatusLamp } from '../../../../shared/components/StatusLamp';
import { RelativeTime } from '../../../../shared/components/RelativeTime';
import { formatDurationCompact } from '../../../../shared/utils/time';

interface TaskLifecycleProps {
  readonly createdLabel: string;
  readonly created: number;
  readonly terminalLabel: string;
  readonly terminalLabelColor: string;
  readonly terminalTime?: string;
  readonly terminalTimestamp?: number | null;
  readonly durationSeconds: number | null;
  readonly isRunning: boolean;
}

/**
 * @description Labels the timeline's terminal stop: the clock time, plus how
 * long ago it was when the task carries a terminal timestamp.
 * @param time the formatted clock time, absent while the task runs
 * @param timestamp the same instant in seconds, for the relative suffix
 * @param isRunning whether the task is still in progress
 */
const describeTerminalStop = (
  time: string | undefined,
  timestamp: number | null | undefined,
  isRunning: boolean,
): ReactNode => {
  if (isRunning || !time) {
    return 'in progress';
  }

  if (!timestamp) {
    return time;
  }
  return (
    <>
      {time} · <RelativeTime value={timestamp} />
    </>
  );
};

/**
 * @description Horizontal two-stop timeline: task creation, the span the
 * watcher spent polling Argo CD, and the terminal state. The API
 * reports no events in between, so there are none to draw.
 */
export const TaskLifecycle = ({
  createdLabel,
  created,
  terminalLabel,
  terminalLabelColor,
  terminalTime,
  terminalTimestamp,
  durationSeconds,
  isRunning,
}: TaskLifecycleProps) => {
  const theme = useTheme();

  return (
    <Stack
      direction={{ xs: 'column', sm: 'row' }}
      spacing={2}
      sx={{
        alignItems: { xs: 'flex-start', sm: 'center' },
        border: `1px solid ${theme.palette.divider}`,
        borderRadius: `${tokens.radiusLg}px`,
        backgroundColor: 'background.paper',
        padding: 2,
      }}
    >
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', flexShrink: 0 }}>
        <StatusLamp color={theme.palette.text.secondary} />
        <Box>
          <Typography sx={{ fontSize: 13, fontWeight: 500 }}>Task created</Typography>
          <Typography sx={{ fontFamily: tokens.fontMono, fontSize: 12, color: 'text.secondary' }}>
            {createdLabel} · <RelativeTime value={created} />
          </Typography>
        </Box>
      </Stack>

      <Box sx={{ flexGrow: 1, minWidth: 80, width: { xs: '100%', sm: 'auto' } }}>
        <Typography
          sx={{ fontSize: 12, color: 'text.secondary', textAlign: 'center', mb: 1 }}
        >
          watching Argo CD{durationSeconds !== null ? ` · ${formatDurationCompact(durationSeconds)}` : ''}
        </Typography>
        <Box
          aria-hidden
          sx={{
            height: 4,
            borderRadius: '2px',
            ...(isRunning
              ? {
                  backgroundImage: `repeating-linear-gradient(90deg, ${terminalLabelColor} 0 12px, transparent 12px 16px)`,
                }
              : { backgroundColor: terminalLabelColor }),
          }}
        />
      </Box>

      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', flexShrink: 0 }}>
        <StatusLamp color={terminalLabelColor} live={isRunning} />
        <Box>
          <Typography sx={{ fontSize: 13, fontWeight: 500, color: terminalLabelColor }}>
            {terminalLabel}
          </Typography>
          <Typography sx={{ fontFamily: tokens.fontMono, fontSize: 12, color: 'text.secondary' }}>
            {describeTerminalStop(terminalTime, terminalTimestamp, isRunning)}
          </Typography>
        </Box>
      </Stack>
    </Stack>
  );
};
