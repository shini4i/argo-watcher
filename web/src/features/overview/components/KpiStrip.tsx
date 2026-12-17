import { Box, Skeleton, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { StatusLamp } from '../../../shared/components/StatusLamp';
import { formatDurationCompact } from '../../../shared/utils/time';
import { tokens } from '../../../theme/tokens';
import { appStateColor } from '../appStateColors';
import type { AppState, OverviewKpis } from '../deriveOverview';
import { WINDOW_LABELS, type OverviewWindow } from '../types';

interface KpiStripProps {
  readonly kpis: OverviewKpis;
  readonly window: OverviewWindow;
  readonly isPending: boolean;
}

/** Height is fixed so the skeleton and the loaded figures do not shift the page. */
const CELL_HEIGHT = 112;

const GRID_COLUMNS = { xs: '1fr 1fr', md: 'repeat(4, 1fr)' };

interface CellProps {
  readonly label: string;
  readonly value: string;
  readonly sub: string;
  /** Status the figure counts. Its lamp is lit only while the count is above zero. */
  readonly lamp?: { readonly state: AppState; readonly count: number };
}

const Cell = ({ label, value, sub, lamp }: CellProps) => {
  const isDark = useTheme().palette.mode === 'dark';
  return (
    <Box sx={{ backgroundColor: 'background.paper', padding: 2, height: CELL_HEIGHT, minWidth: 0 }}>
      <Typography
        sx={{ display: 'flex', alignItems: 'center', gap: 1, fontSize: 13, color: 'text.secondary' }}
      >
        {lamp && (
          <StatusLamp color={lamp.count > 0 ? appStateColor(lamp.state, isDark) : undefined} />
        )}
        {label}
      </Typography>
      <Typography
        sx={{ fontSize: 28, fontWeight: 500, lineHeight: '36px', mt: 0.5, fontVariantNumeric: 'tabular-nums' }}
      >
        {value}
      </Typography>
      <Typography sx={{ fontSize: 12, color: 'text.secondary' }}>{sub}</Typography>
    </Box>
  );
};

/**
 * @description The window's headline numbers. They are exact sums of the
 * backend's per-app counts, not a sample, so they need no caveat.
 */
export const KpiStrip = ({ kpis, window, isPending }: KpiStripProps) => {
  const windowText = `in the last ${WINDOW_LABELS[window]}`;

  if (isPending) {
    // As tall as the loaded strip: its rows of cells plus the 1px rules around them.
    return (
      <Skeleton
        variant="rounded"
        sx={{ height: { xs: 2 * CELL_HEIGHT + 3, md: CELL_HEIGHT + 2 } }}
      />
    );
  }

  return (
    <Box
      sx={{
        display: 'grid',
        // The container shows through the gaps and the padding, which draws every rule.
        gap: '1px',
        padding: '1px',
        backgroundColor: 'divider',
        borderRadius: `${tokens.radiusLg}px`,
        overflow: 'hidden',
        gridTemplateColumns: GRID_COLUMNS,
      }}
    >
      <Cell
        label="Running now"
        value={String(kpis.runningNow)}
        sub="deployments in flight"
        lamp={{ state: 'running', count: kpis.runningNow }}
      />
      <Cell
        label="Failed"
        value={String(kpis.failed)}
        sub={windowText}
        lamp={{ state: 'failing', count: kpis.failed }}
      />
      <Cell
        label="Deployed"
        value={String(kpis.deployed)}
        sub={windowText}
        lamp={{ state: 'deployed', count: kpis.deployed }}
      />
      <Cell
        label="Median duration"
        value={kpis.medianDurationSeconds > 0 ? formatDurationCompact(kpis.medianDurationSeconds) : '—'}
        sub="across applications"
      />
    </Box>
  );
};
