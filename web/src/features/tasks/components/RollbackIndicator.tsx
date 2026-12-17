import RestoreIcon from '@mui/icons-material/Restore';
import { Box, Tooltip } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { tokens } from '../../../theme/tokens';

export interface RollbackIndicatorProps {
  readonly isRollback?: boolean;
  /** `medium` matches StatusLabel, for placing the badge beside one. */
  readonly size?: 'small' | 'medium';
}

/** `medium` matches StatusLabel's height so the two read as one row of labels. */
const SIZES = {
  small: { height: 20, padding: '0 6px', iconSize: 12 },
  medium: { height: 24, padding: '0 8px', iconSize: 14 },
} as const;

/**
 * @description Chip flagging a deployment that returns to a previously deployed
 * version; renders nothing otherwise. It qualifies the deployment rather than its
 * outcome, so it accompanies the application name rather than the status.
 * @param size `medium` where it sits beside a StatusLabel, `small` in a table row
 */
export const RollbackIndicator = ({ isRollback, size = 'small' }: RollbackIndicatorProps) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === 'dark';

  if (!isRollback) {
    return null;
  }

  const metrics = SIZES[size];

  return (
    <Tooltip title="Rollback to a previously deployed version">
      <Box
        component="span"
        sx={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: '4px',
          height: metrics.height,
          padding: metrics.padding,
          borderRadius: `${tokens.radiusSm}px`,
          backgroundColor: isDark ? tokens.surface2Dark : tokens.surface2,
          color: 'text.secondary',
          fontSize: 12,
          fontWeight: 500,
          whiteSpace: 'nowrap',
          flexShrink: 0,
        }}
      >
        <RestoreIcon aria-hidden sx={{ fontSize: metrics.iconSize }} />
        Rollback
      </Box>
    </Tooltip>
  );
};
