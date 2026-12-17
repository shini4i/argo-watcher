import { useEffect, useMemo } from 'react';
import { Box, Stack, Typography } from '@mui/material';
import { useStoredState } from '../../shared/hooks/useStoredState';
import { tokens } from '../../theme/tokens';
import { describeReadFailure } from '../../data/readFailure';
import { EmptyState, EmptyStateCta } from '../tasks/components/EmptyState';
import { PillTabs } from '../tasks/components/PillTabs';
import { AllApplications } from './components/AllApplications';
import { AttentionCards } from './components/AttentionCards';
import { KpiStrip } from './components/KpiStrip';
import { PinnedApps } from './components/PinnedApps';
import { SectionHeading } from './components/SectionHeading';
import { deriveKpis, needsAttention, rankByAttention } from './deriveOverview';
import { useAppSummaries } from './useAppSummaries';
import { usePinnedApps } from './usePinnedApps';
import { isOverviewWindow, WINDOW_LABELS, type OverviewWindow } from './types';

const WINDOW_STORE_KEY = 'overview.window';

const WINDOW_TABS = (['24h', '7d', '30d'] as const).map(id => ({
  id,
  label: WINDOW_LABELS[id],
}));

/** Routed at `/overview`. */
export const OverviewPage = () => {
  const [storedWindow, setStoredWindow] = useStoredState<OverviewWindow>(WINDOW_STORE_KEY, '24h');
  const window: OverviewWindow = isOverviewWindow(storedWindow) ? storedWindow : '24h';
  const { apps, range, isPending, isRefreshing, error, refetch } = useAppSummaries(window);
  const { pinned, pin, unpin, shareLink } = usePinnedApps();

  useEffect(() => {
    const previousTitle = document.title;
    document.title = 'Overview — Argo Watcher';
    return () => {
      document.title = previousTitle;
    };
  }, []);

  const kpis = useMemo(() => deriveKpis(apps), [apps]);
  const attention = useMemo(() => rankByAttention(apps.filter(needsAttention)), [apps]);
  const appNames = useMemo(
    () => apps.map(summary => summary.app).sort((left, right) => left.localeCompare(right)),
    [apps],
  );

  const windowSelector = (
    <PillTabs
      tabs={WINDOW_TABS}
      value={window}
      onChange={next => setStoredWindow(isOverviewWindow(next) ? next : '24h')}
      ariaLabel="Time window"
      height={36}
    />
  );

  // A failed fetch must never render zeros, which would read as "all clear".
  if (error && !isPending) {
    const failure = describeReadFailure(error);
    return (
      <Stack spacing={2.5} sx={{ mt: { xs: 1.5, sm: 2 }, px: { xs: 1, md: 0 } }}>
        <EmptyState
          icon="error"
          title={failure.title}
          description={failure.detail}
          hint={failure.hint}
          cta={<EmptyStateCta label="Retry" onClick={refetch} />}
        />
      </Stack>
    );
  }

  return (
    <Stack
      spacing={4}
      // A window switch keeps the previous numbers mounted and fades them, so
      // the page reports that it is working without every section unmounting.
      aria-busy={isRefreshing}
      sx={{
        my: 3,
        mx: 'auto',
        width: '100%',
        maxWidth: tokens.pageMaxWidth,
        px: { xs: 1, md: 0 },
        opacity: isRefreshing ? 0.65 : 1,
        transition: 'opacity 120ms ease',
      }}
    >
      <Stack direction="row" spacing={2} useFlexGap sx={{ alignItems: 'center', flexWrap: 'wrap' }}>
        <Box sx={{ flexGrow: 1 }}>
          <Typography component="h1" sx={{ fontSize: 24, fontWeight: 500, lineHeight: '32px' }}>
            Overview
          </Typography>
          <Typography sx={{ fontSize: 13, color: 'text.secondary', minHeight: 20 }}>
            {!isPending &&
              `${apps.length} ${apps.length === 1 ? 'application' : 'applications'} deployed in the last ${WINDOW_LABELS[window]}`}
          </Typography>
        </Box>
        {windowSelector}
      </Stack>

      <KpiStrip kpis={kpis} window={window} isPending={isPending} />

      <PinnedApps
        pinned={pinned}
        summaries={apps}
        range={range}
        allAppNames={appNames}
        shareLink={shareLink}
        isPending={isPending}
        onPin={pin}
        onUnpin={unpin}
      />

      <Box component="section">
        <Box sx={{ mb: 1.5 }}>
          <SectionHeading>Needs attention</SectionHeading>
        </Box>
        <AttentionCards summaries={attention} range={range} isPending={isPending} />
      </Box>

      {!isPending && apps.length === 0 ? (
        <EmptyState
          icon="inbox"
          title="No deployments in this window"
          description="Widen the window, or wait for the next deployment to land."
        />
      ) : (
        !isPending && <AllApplications summaries={apps} range={range} />
      )}
    </Stack>
  );
};
