import { Box, IconButton, Stack, TableCell, TableRow, Tooltip, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import ContentCopyIcon from '@mui/icons-material/ContentCopy';
import { StatusLamp } from '../../../shared/components/StatusLamp';
import { tokens } from '../../../theme/tokens';
import { useCopyToClipboard } from '../../../shared/hooks/useCopyToClipboard';
import type { FailureSummary } from '../utils/failureReason';
import { failureToneColor, type FailureTone } from '../utils/failureTone';

/** Width of the row's View button, in px, so the copy action is centred beneath it. */
const VIEW_BUTTON_WIDTH = 64;

interface TaskFailureRowProps {
  readonly summary: FailureSummary;
  readonly colSpan: number;
  /** `neutral` covers a reason that reports an outcome rather than a failure. */
  readonly tone?: FailureTone;
}

/**
 * @description Full-width panel under a row that carries a status reason: the
 * extracted headline, the raw reason on one truncated line, and a copy action.
 * Always open — the reason is why the row is being read. The row's own View
 * button leads to the untruncated text.
 */
export const TaskFailureRow = ({ summary, colSpan, tone = 'error' }: TaskFailureRowProps) => {
  const theme = useTheme();
  const copy = useCopyToClipboard();
  const isDark = theme.palette.mode === 'dark';

  return (
    <TableRow>
      <TableCell
        colSpan={colSpan}
        sx={{
          // The next task's own top border closes this block off, so the row
          // and its panel read as one unit.
          borderTop: 'none',
          borderBottom: 'none',
          padding: '0 16px 12px',
        }}
      >
        <Stack
          direction="row"
          spacing={1.5}
          sx={{
            alignItems: 'center',
            backgroundColor: isDark ? tokens.surface2Dark : tokens.surface2,
            borderRadius: `${tokens.radiusMd}px`,
            padding: '8px 0 8px 12px',
          }}
        >
          <StatusLamp color={failureToneColor(tone, isDark)} />
          <Box sx={{ minWidth: 0, flexGrow: 1 }}>
            <Typography
              sx={{
                fontSize: 13,
                fontWeight: 500,
                overflow: 'hidden',
                textOverflow: 'ellipsis',
                whiteSpace: 'nowrap',
              }}
            >
              {summary.headline}
            </Typography>
            {summary.detail && (
              <Typography
                sx={{
                  fontFamily: tokens.fontMono,
                  fontSize: 12,
                  color: 'text.secondary',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  whiteSpace: 'nowrap',
                }}
              >
                {summary.detail}
              </Typography>
            )}
          </Box>
          <Box sx={{ width: VIEW_BUTTON_WIDTH, flexShrink: 0, textAlign: 'center' }}>
            <Tooltip title="Copy reason">
              <IconButton
                size="small"
                aria-label="Copy reason"
                sx={{ color: 'text.secondary' }}
                onClick={event => {
                  event.stopPropagation();
                  void copy(summary.raw, 'Reason');
                }}
              >
                <ContentCopyIcon sx={{ fontSize: 16 }} />
              </IconButton>
            </Tooltip>
          </Box>
        </Stack>
      </TableCell>
    </TableRow>
  );
};
