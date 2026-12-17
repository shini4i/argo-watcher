import { Box } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { tokens } from '../../../theme/tokens';
import { describeTaskStatus } from '../../tasks/utils/statusPresentation';
import { RECENT_OUTCOME_SLOTS } from '../deriveOverview';

interface RecentOutcomeStripProps {
  /** Newest first, at most `RECENT_OUTCOME_SLOTS` are drawn. */
  readonly statuses: readonly string[];
  /** Height in px; the strip fills the width it is given. */
  readonly height: number;
}

/**
 * @description The last N outcomes as one lamp each, oldest on the left so it
 * reads as a timeline. Empty slots stay drawn, so a young application is
 * visibly young rather than looking like a shorter history of successes.
 */
export const RecentOutcomeStrip = ({ statuses, height }: RecentOutcomeStripProps) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === 'dark';
  const oldestFirst = statuses.slice(0, RECENT_OUTCOME_SLOTS).reverse().map(describeTaskStatus);
  const missing = RECENT_OUTCOME_SLOTS - oldestFirst.length;
  const slotSx = { height, borderRadius: '2px' };

  return (
    <Box
      role="img"
      aria-label={`Last ${oldestFirst.length} outcomes, oldest first: ${oldestFirst
        .map(outcome => outcome.displayLabel)
        .join(', ')}`}
      sx={{
        display: 'grid',
        gridTemplateColumns: `repeat(${RECENT_OUTCOME_SLOTS}, 1fr)`,
        gap: '4px',
      }}
    >
      {Array.from({ length: missing }, (_unused, index) => (
        <Box
          key={`empty-${index}`}
          sx={{ ...slotSx, backgroundColor: isDark ? tokens.lampUnlitDark : tokens.lampUnlit }}
        />
      ))}
      {oldestFirst.map((outcome, index) => (
        <Box
          key={`${outcome.label}-${index}`}
          title={outcome.displayLabel}
          sx={{ ...slotSx, backgroundColor: isDark ? outcome.lampDark : outcome.lamp }}
        />
      ))}
    </Box>
  );
};
