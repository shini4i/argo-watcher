import type { ReactNode } from 'react';
import { Box, Skeleton, Stack, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { BlockLink } from '../../../shared/components/links';
import { tokens } from '../../../theme/tokens';
import { StatusLamp } from '../../../shared/components/StatusLamp';
import { RelativeTime } from '../../../shared/components/RelativeTime';
import { formatDurationCompact } from '../../../shared/utils/time';
import { describeTaskStatus } from '../../tasks/utils/statusPresentation';
import { summariseFailure } from '../../tasks/utils/failureReason';
import { deriveAppState, type AppState } from '../deriveOverview';
import { appStateColor } from '../appStateColors';
import { RecentOutcomeStrip } from './RecentOutcomeStrip';
import { historySearch } from '../historySearch';
import type { AppSummary, TimeRange } from '../types';

interface AttentionCardsProps {
  readonly summaries: readonly AppSummary[];
  /** The range the summaries cover; each card links to History over it. */
  readonly range: TimeRange;
  readonly isPending: boolean;
}

const CARD_HEIGHT = 148;

const STATE_TEXT: Readonly<Record<AppState, string>> = {
  failing: 'Failing',
  running: 'Deploying',
  deployed: 'Deployed',
  idle: 'Idle',
};

/** The last-event line names the failure when there is one; that is the point. */
const lastEventText = (summary: AppSummary): ReactNode => {
  const failure = summariseFailure(summary.last_status_reason);
  if (failure) {
    return failure.headline;
  }
  const descriptor = describeTaskStatus(summary.last_status);
  return (
    <>
      {descriptor.displayLabel} <RelativeTime value={summary.last_created} />
    </>
  );
};

const AttentionCard = ({ summary, range }: { summary: AppSummary; range: TimeRange }) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === 'dark';
  const state = deriveAppState(summary);
  const stateColor = appStateColor(state, isDark);
  const failureRate = summary.total > 0 ? Math.round((summary.failed / summary.total) * 100) : 0;

  return (
    <BlockLink
      to="/history"
      search={historySearch(summary.app, range)}
      sx={{
        display: 'block',
        textDecoration: 'none',
        color: 'inherit',
        border: `1px solid ${theme.palette.divider}`,
        borderRadius: `${tokens.radiusLg}px`,
        backgroundColor: 'background.paper',
        padding: 2,
        minHeight: CARD_HEIGHT,
        minWidth: 0,
        transition: 'background-color 150ms ease',
        '&:hover': {
          backgroundColor: isDark ? tokens.rowHoverDark : tokens.rowHoverLight,
        },
      }}
    >
      <Stack direction="row" spacing={2} sx={{ alignItems: 'flex-start', minWidth: 0 }}>
        <Box sx={{ minWidth: 0, flexGrow: 1 }}>
          <Typography noWrap sx={{ fontSize: 14, fontWeight: 500 }} title={summary.app}>
            {summary.app}
          </Typography>
          <Typography
            noWrap
            sx={{ fontFamily: tokens.fontMono, fontSize: 12, color: 'text.secondary' }}
            title={summary.project}
          >
            {summary.project}
          </Typography>
        </Box>
        <Stack direction="row" spacing={1} sx={{ alignItems: 'center', flexShrink: 0 }}>
          <StatusLamp color={stateColor} live={state === 'running'} />
          <Typography component="span" sx={{ fontSize: 13, fontWeight: 500, color: stateColor }}>
            {STATE_TEXT[state]}
          </Typography>
        </Stack>
      </Stack>

      <Box sx={{ my: 1.5 }}>
        <RecentOutcomeStrip statuses={summary.recent_statuses} height={20} />
      </Box>

      <Typography sx={{ fontSize: 12, color: 'text.secondary' }}>
        {summary.failed}/{summary.total} failed ({failureRate}%)
        {summary.median_duration_seconds > 0
          ? ` · median ${formatDurationCompact(summary.median_duration_seconds)}`
          : ''}
      </Typography>
      <Typography
        noWrap
        sx={{ fontSize: 12, color: 'text.secondary' }}
        title={summary.last_status_reason || undefined}
      >
        {lastEventText(summary)}
      </Typography>
    </BlockLink>
  );
};

/**
 * @description Cards for the applications that failed or are deploying in the
 * window, ranked failing first. A clean application is left to the list below —
 * a card per app would bury what needs attention.
 */
export const AttentionCards = ({ summaries, range, isPending }: AttentionCardsProps) => {
  if (isPending) {
    return (
      <Box sx={{ display: 'grid', gap: 2, gridTemplateColumns: { xs: '1fr', md: '1fr 1fr' } }}>
        <Skeleton variant="rounded" height={CARD_HEIGHT} />
        <Skeleton variant="rounded" height={CARD_HEIGHT} />
      </Box>
    );
  }

  if (summaries.length === 0) {
    return (
      <Typography sx={{ fontSize: 13, color: 'text.secondary' }}>
        Nothing failing or deploying in this window.
      </Typography>
    );
  }

  return (
    <Box
      sx={{
        display: 'grid',
        gap: 2,
        gridTemplateColumns: { xs: '1fr', md: '1fr 1fr', lg: 'repeat(3, 1fr)' },
      }}
    >
      {summaries.map(summary => (
        <AttentionCard key={summary.app} summary={summary} range={range} />
      ))}
    </Box>
  );
};
