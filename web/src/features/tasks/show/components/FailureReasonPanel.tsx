import { useState } from 'react';
import { Box, Button, Collapse, Stack, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import ExpandMoreIcon from '@mui/icons-material/ExpandMore';
import { tokens } from '../../../../theme/tokens';
import { StatusLamp } from '../../../../shared/components/StatusLamp';
import { useCopyToClipboard } from '../../../../shared/hooks/useCopyToClipboard';
import type { FailureSummary } from '../../utils/failureReason';
import { failureToneColor, type FailureTone } from '../../utils/failureTone';

interface FailureReasonPanelProps {
  readonly summary: FailureSummary;
  /** `neutral` covers a reason that reports an outcome rather than a failure. */
  readonly tone: FailureTone;
}

/**
 * @description First content block of the detail page when the task carries a
 * status reason: the extracted headline, and the raw text from Argo CD behind a
 * disclosure. The raw text is always reachable — extraction is best-effort.
 */
export const FailureReasonPanel = ({ summary, tone }: FailureReasonPanelProps) => {
  const theme = useTheme();
  const copy = useCopyToClipboard();
  const [open, setOpen] = useState(false);
  const isError = tone === 'error';
  const isDark = theme.palette.mode === 'dark';

  return (
    <Box
      sx={{
        backgroundColor: 'background.paper',
        border: `1px solid ${theme.palette.divider}`,
        borderRadius: `${tokens.radiusLg}px`,
        padding: 2,
      }}
    >
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', mb: 1 }}>
        <StatusLamp color={failureToneColor(tone, isDark)} />
        <Typography component="h2" sx={{ fontSize: 13, color: 'text.secondary', flexGrow: 1 }}>
          {isError ? 'Why it failed' : 'Status reason'}
        </Typography>
        <Button
          size="small"
          variant="outlined"
          onClick={() => void copy(summary.raw, 'Reason')}
        >
          Copy reason
        </Button>
      </Stack>

      <output aria-live="polite" style={{ display: 'block' }}>
        <Typography sx={{ fontSize: 16, fontWeight: 500, overflowWrap: 'anywhere' }}>
          {summary.headline}
        </Typography>
      </output>

      <Button
        size="small"
        onClick={() => setOpen(previous => !previous)}
        aria-expanded={open}
        endIcon={
          <ExpandMoreIcon
            sx={{ transform: open ? 'rotate(180deg)' : 'none', transition: 'transform 150ms' }}
          />
        }
        sx={{ color: 'text.secondary', mt: 1, ml: -0.5 }}
      >
        Full reason from Argo CD ({summary.lineCount} {summary.lineCount === 1 ? 'line' : 'lines'})
      </Button>
      <Collapse in={open}>
        <Typography
          component="pre"
          sx={{
            fontFamily: tokens.fontMono,
            fontSize: 12,
            lineHeight: 1.6,
            backgroundColor: isDark ? tokens.canvasDark : tokens.surface2,
            borderRadius: `${tokens.radiusSm}px`,
            padding: 1.5,
            margin: 0,
            whiteSpace: 'pre-wrap',
            // Argo CD embeds object specs as space-free JSON; break inside them.
            overflowWrap: 'anywhere',
          }}
        >
          {summary.raw}
        </Typography>
      </Collapse>
    </Box>
  );
};
