import { useState } from 'react';
import { Autocomplete, Box, Button, IconButton, Skeleton, Stack, TextField, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import PushPinIcon from '@mui/icons-material/PushPin';
import AddIcon from '@mui/icons-material/Add';
import LinkIcon from '@mui/icons-material/Link';
import { BlockLink } from '../../../shared/components/links';
import { StatusLamp } from '../../../shared/components/StatusLamp';
import { tokens } from '../../../theme/tokens';
import { useCopyToClipboard } from '../../../shared/hooks/useCopyToClipboard';
import { deriveAppState, type AppState } from '../deriveOverview';
import { appStateColor } from '../appStateColors';
import { historySearch } from '../historySearch';
import { SectionHeading } from './SectionHeading';
import type { AppSummary, TimeRange } from '../types';

interface PinnedAppsProps {
  readonly pinned: readonly string[];
  readonly summaries: readonly AppSummary[];
  /** The range the summaries cover; each tile links to History over it. */
  readonly range: TimeRange;
  readonly allAppNames: readonly string[];
  readonly shareLink: string;
  readonly isPending: boolean;
  readonly onPin: (app: string) => void;
  readonly onUnpin: (app: string) => void;
}

const TILE_HEIGHT = 64;

const STATE_TEXT: Readonly<Record<AppState, string>> = {
  failing: 'Failing',
  running: 'Deploying',
  deployed: 'Healthy',
  idle: 'No deployments in window',
};

/** `idle` covers both "nothing happened" and "nothing landed"; say which. */
const stateText = (state: AppState, summary?: AppSummary): string =>
  state === 'idle' && (summary?.total ?? 0) > 0 ? 'No successful deploy' : STATE_TEXT[state];

/**
 * A pinned app with no deployment in the window still gets a tile — that the
 * app has been quiet is itself the answer the reader wanted.
 */
const Tile = ({
  app,
  summary,
  range,
  onUnpin,
}: {
  app: string;
  summary?: AppSummary;
  range: TimeRange;
  onUnpin: (app: string) => void;
}) => {
  const theme = useTheme();
  const state: AppState = summary ? deriveAppState(summary) : 'idle';
  const stateColor = appStateColor(state, theme.palette.mode === 'dark');

  return (
    <Box
      sx={{
        border: `1px solid ${theme.palette.divider}`,
        borderRadius: `${tokens.radiusMd}px`,
        backgroundColor: 'background.paper',
        padding: 1.5,
        height: TILE_HEIGHT,
        display: 'flex',
        alignItems: 'flex-start',
        gap: 1,
        minWidth: 0,
      }}
    >
      <Box sx={{ display: 'flex', alignItems: 'center', height: 20, flexShrink: 0 }}>
        <StatusLamp color={state === 'idle' ? undefined : stateColor} live={state === 'running'} />
      </Box>
      <Box sx={{ minWidth: 0, flexGrow: 1 }}>
        <BlockLink
          to="/history"
          search={historySearch(app, range)}
          sx={{
            display: 'block',
            fontSize: 13,
            fontWeight: 500,
            color: 'text.primary',
            textDecoration: 'none',
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            whiteSpace: 'nowrap',
            '&:hover': { textDecoration: 'underline' },
          }}
        >
          {app}
        </BlockLink>
        <Typography sx={{ fontSize: 12, color: stateColor }}>{stateText(state, summary)}</Typography>
      </Box>
      <IconButton
        aria-label={`Unpin ${app}`}
        size="small"
        onClick={() => onUnpin(app)}
        sx={{ padding: 0.25, flexShrink: 0 }}
      >
        <PushPinIcon sx={{ fontSize: 16 }} />
      </IconButton>
    </Box>
  );
};

const PinPicker = ({
  allAppNames,
  pinned,
  onPin,
}: {
  allAppNames: readonly string[];
  pinned: readonly string[];
  onPin: (app: string) => void;
}) => {
  const [open, setOpen] = useState(false);
  const options = allAppNames.filter(name => !pinned.includes(name));

  if (!open) {
    return (
      <Button
        size="small"
        variant="outlined"
        startIcon={<AddIcon />}
        onClick={() => setOpen(true)}
      >
        Pin an app
      </Button>
    );
  }

  return (
    <Autocomplete
      size="small"
      open
      options={options}
      autoHighlight
      onChange={(_event, value) => {
        if (value) {
          onPin(value);
        }
        setOpen(false);
      }}
      onBlur={() => setOpen(false)}
      // The label rather than a bare aria-label: overriding the input's props
      // costs the Autocomplete the ref it needs to find its own input.
      renderInput={params => (
        <TextField {...params} autoFocus label="Pin an application" />
      )}
      sx={{ width: 260 }}
    />
  );
};

/**
 * @description Applications the reader chose to watch, always first and always
 * shown whatever the window. Pins live in this browser only; "Copy view link"
 * is how a set is shared.
 */
export const PinnedApps = ({
  pinned,
  summaries,
  range,
  allAppNames,
  shareLink,
  isPending,
  onPin,
  onUnpin,
}: PinnedAppsProps) => {
  const copy = useCopyToClipboard();
  const byApp = new Map(summaries.map(summary => [summary.app, summary]));

  return (
    <Box component="section">
      <Stack
        direction="row"
        spacing={1.5}
        useFlexGap
        sx={{ alignItems: 'center', flexWrap: 'wrap', minHeight: 40 }}
      >
        <SectionHeading>My apps</SectionHeading>
        <Typography sx={{ fontSize: 13, color: 'text.secondary', flexGrow: 1 }}>
          {pinned.length} pinned
          {pinned.length === 0 ? ' · pin the applications you own to keep them here' : ''}
        </Typography>
        <Button
          size="small"
          startIcon={<LinkIcon />}
          onClick={() => void copy(shareLink, 'View link')}
          disabled={pinned.length === 0}
        >
          Copy view link
        </Button>
        <PinPicker allAppNames={allAppNames} pinned={pinned} onPin={onPin} />
      </Stack>

      {pinned.length > 0 && (
        <Box
          sx={{
            display: 'grid',
            gap: 2,
            mt: 1.5,
            gridTemplateColumns: { xs: '1fr', sm: '1fr 1fr', md: 'repeat(4, 1fr)' },
          }}
        >
          {isPending
            ? pinned.map(app => <Skeleton key={app} variant="rounded" height={TILE_HEIGHT} />)
            : pinned.map(app => (
                <Tile key={app} app={app} summary={byApp.get(app)} range={range} onUnpin={onUnpin} />
              ))}
        </Box>
      )}
    </Box>
  );
};
