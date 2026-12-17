import { Stack, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { StatusLamp } from '../../../shared/components/StatusLamp';
import { describeTaskStatus, isFailedStatus, isRunningStatus } from '../utils/statusPresentation';

export interface StatusLabelProps {
  readonly status?: string | null;
}

/**
 * @description A task's status as a lamp beside its label. Only a failure colours
 * the text too, so it stands out in a column where most rows are fine.
 */
export const StatusLabel = ({ status }: StatusLabelProps) => {
  const theme = useTheme();
  const presentation = describeTaskStatus(status);
  const lampColor = theme.palette.mode === 'dark' ? presentation.lampDark : presentation.lamp;

  return (
    <Stack
      component="span"
      direction="row"
      spacing={1}
      role="status"
      aria-label={presentation.label}
      sx={{ display: 'inline-flex', alignItems: 'center', height: 24, whiteSpace: 'nowrap' }}
    >
      <StatusLamp color={lampColor} live={isRunningStatus(status)} />
      <Typography
        component="span"
        sx={{
          fontSize: 13,
          fontWeight: 500,
          color: isFailedStatus(status) ? lampColor : 'text.primary',
        }}
      >
        {presentation.displayLabel}
      </Typography>
    </Stack>
  );
};
