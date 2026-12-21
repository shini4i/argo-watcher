import { useMemo, useState } from 'react';
import { Box, InputAdornment, Stack, TextField, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import SearchIcon from '@mui/icons-material/Search';
import { BlockLink } from '../../../shared/components/links';
import { StatusLamp } from '../../../shared/components/StatusLamp';
import { tokens } from '../../../theme/tokens';
import { RelativeTime } from '../../../shared/components/RelativeTime';
import { formatDurationCompact } from '../../../shared/utils/time';
import { describeTaskStatus, isRunningStatus } from '../../tasks/utils/statusPresentation';
import { deriveAppState } from '../deriveOverview';
import { historySearch } from '../historySearch';
import { RecentOutcomeStrip } from './RecentOutcomeStrip';
import { SectionHeading } from './SectionHeading';
import type { AppSummary, TimeRange } from '../types';

interface AllApplicationsProps {
  readonly summaries: readonly AppSummary[];
  /** The range the summaries cover; each row links to History over it. */
  readonly range: TimeRange;
}

const ROW_HEIGHT = 40;

/** Lamp, application, project, recent outcomes, run counts, last event, median duration. */
const ROW_COLUMNS = '8px minmax(160px, 1.2fr) minmax(160px, 1.2fr) 148px 136px minmax(168px, 1fr) 120px';

/** Narrowest a row may get, in px, before the list scrolls sideways. */
const ROW_MIN_WIDTH = 1028;

const Row = ({ summary, range }: { summary: AppSummary; range: TimeRange }) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === 'dark';
  const descriptor = describeTaskStatus(summary.last_status);
  const state = deriveAppState(summary);
  const lampColor = isDark ? descriptor.lampDark : descriptor.lamp;

  return (
    <BlockLink
      to="/history"
      search={historySearch(summary.app, range)}
      sx={{
        display: 'grid',
        gridTemplateColumns: ROW_COLUMNS,
        minWidth: ROW_MIN_WIDTH,
        gap: 2,
        alignItems: 'center',
        height: ROW_HEIGHT,
        px: 2,
        textDecoration: 'none',
        color: 'inherit',
        borderTop: `1px solid ${theme.palette.divider}`,
        '&:hover': { backgroundColor: isDark ? tokens.rowHoverDark : tokens.rowHoverLight },
      }}
    >
      <StatusLamp
        color={state === 'idle' ? undefined : lampColor}
        live={isRunningStatus(summary.last_status)}
      />
      <Typography noWrap sx={{ fontSize: 14 }} title={summary.app}>
        {summary.app}
      </Typography>
      <Typography
        noWrap
        sx={{ fontFamily: tokens.fontMono, fontSize: 12, color: 'text.secondary' }}
        title={summary.project}
      >
        {summary.project}
      </Typography>
      <RecentOutcomeStrip statuses={summary.recent_statuses} height={12} />
      <Typography noWrap sx={{ fontSize: 13, color: 'text.secondary', fontVariantNumeric: 'tabular-nums' }}>
        {summary.total} {summary.total === 1 ? 'run' : 'runs'} · {summary.failed} failed
      </Typography>
      <Typography noWrap sx={{ fontSize: 13, color: 'text.secondary' }}>
        {descriptor.displayLabel} <RelativeTime value={summary.last_created} />
      </Typography>
      <Typography
        noWrap
        sx={{ fontSize: 13, color: 'text.secondary', textAlign: 'right', fontVariantNumeric: 'tabular-nums' }}
      >
        {summary.median_duration_seconds > 0
          ? `median ${formatDurationCompact(summary.median_duration_seconds)}`
          : '—'}
      </Typography>
    </BlockLink>
  );
};

/**
 * @description Every application with a deployment in the window, one compact
 * row each, searchable. This is the long tail the attention cards leave out.
 */
export const AllApplications = ({ summaries, range }: AllApplicationsProps) => {
  const theme = useTheme();
  const [query, setQuery] = useState('');

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      return summaries;
    }
    return summaries.filter(
      summary =>
        summary.app.toLowerCase().includes(needle) ||
        summary.project.toLowerCase().includes(needle),
    );
  }, [summaries, query]);

  const sorted = useMemo(
    () => [...filtered].sort((a, b) => a.app.localeCompare(b.app)),
    [filtered],
  );

  return (
    <Box
      sx={{
        border: `1px solid ${theme.palette.divider}`,
        borderRadius: `${tokens.radiusLg}px`,
        backgroundColor: 'background.paper',
        overflow: 'hidden',
      }}
    >
      <Stack
        direction={{ xs: 'column', sm: 'row' }}
        spacing={1.5}
        sx={{ alignItems: { sm: 'center' }, px: 2, py: 1.5 }}
      >
        <SectionHeading>All applications</SectionHeading>
        <Typography sx={{ fontSize: 13, color: 'text.secondary', flexGrow: 1 }}>
          {sorted.length} of {summaries.length} in this window
        </Typography>
        <TextField
          size="small"
          value={query}
          onChange={event => setQuery(event.target.value)}
          placeholder="Filter applications"
          slotProps={{
            htmlInput: { 'aria-label': 'Filter applications' },
            input: {
              startAdornment: (
                <InputAdornment position="start">
                  <SearchIcon sx={{ fontSize: 16, color: theme.palette.text.secondary }} />
                </InputAdornment>
              ),
              sx: { height: 32, borderRadius: `${tokens.radiusMd}px`, fontSize: 13 },
            },
          }}
          sx={{ minWidth: 200 }}
        />
      </Stack>

      {/* Contained, so the rows' minimum width does not widen the page. */}
      <Box sx={{ overflowX: 'auto', contain: 'inline-size' }}>
        {sorted.length === 0 ? (
          <Typography
            sx={{
              fontSize: 13,
              color: 'text.secondary',
              px: 2,
              py: 2,
              borderTop: `1px solid ${theme.palette.divider}`,
            }}
          >
            No application matches “{query}”
          </Typography>
        ) : (
          sorted.map(summary => <Row key={summary.app} summary={summary} range={range} />)
        )}
      </Box>
    </Box>
  );
};
