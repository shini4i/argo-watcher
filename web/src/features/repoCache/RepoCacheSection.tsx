import DeleteSweepIcon from '@mui/icons-material/DeleteSweep';
import {
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Skeleton,
  Stack,
  Typography,
} from '@mui/material';
import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { useNotify } from '../../shared/providers/NotificationProvider';
import { RepoCacheUsageBar } from './RepoCacheUsageBar';
import { listRepoCaches, purgeRepoCache, type RepoCacheReplica } from './repoCacheService';

/** How often the list is read: as often as replicas report, faster while a purge is pending. */
const REFRESH_MS = 5_000;
const PENDING_REFRESH_MS = 1_000;

const BAR_LABEL = 'Repository cache volume usage';

/** Which replicas a purge covers: one by name, or every running one. */
type PurgeTarget = { replica: string } | 'all';

const countRepositories = (count: number) => `${count} cached ${count === 1 ? 'repository' : 'repositories'}`;

/** One line on the purge state of a replica, or null when it never finished one. */
const purgeStatus = ({ purge_pending: pending, last_purge: last }: RepoCacheReplica): string | null => {
  if (pending) {
    return 'Purge requested. It runs once the current write-backs finish.';
  }
  if (!last) {
    return null;
  }
  return last.failed
    ? "The last purge failed. The reason is in this replica's log."
    : `The last purge removed ${countRepositories(last.removed)}.`;
};

interface ReplicaCacheProps {
  replica: RepoCacheReplica;
  /** False for a single instance, where a name would only be noise. */
  named: boolean;
  onPurge: () => void;
}

/** The cache volume of one replica with its purge button. */
const ReplicaCache = ({ replica, named, onPurge }: ReplicaCacheProps) => {
  const status = purgeStatus(replica);

  return (
    <Stack spacing={0.75}>
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', justifyContent: 'space-between' }}>
        <Typography variant="body2" sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>
          {named ? replica.name : 'Delete cached GitOps clones'}
        </Typography>
        <Button
          variant="outlined"
          size="small"
          color="warning"
          onClick={onPurge}
          disabled={replica.purge_pending}
          aria-label={named ? `Purge ${replica.name}` : undefined}
          sx={{ flexShrink: 0 }}
        >
          {replica.purge_pending ? 'Purging…' : 'Purge'}
        </Button>
      </Stack>
      <RepoCacheUsageBar usage={replica.usage} label={named ? `${BAR_LABEL} on ${replica.name}` : BAR_LABEL} />
      {status && (
        <Typography
          variant="caption"
          sx={{ color: !replica.purge_pending && replica.last_purge?.failed ? 'error.main' : 'text.secondary' }}
        >
          {status}
        </Typography>
      )}
    </Stack>
  );
};

/**
 * Lists the repository cache of every running replica and purges one or all of them.
 * Render it for privileged users only: the server refuses everyone else.
 */
export const RepoCacheSection = () => {
  const notify = useNotify();
  const [target, setTarget] = useState<PurgeTarget>('all');
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [requesting, setRequesting] = useState(false);
  const { data: replicas, isError, refetch } = useQuery({
    queryKey: ['repo-cache'],
    queryFn: listRepoCaches,
    retry: false,
    refetchInterval: query =>
      query.state.data?.some(replica => replica.purge_pending) ? PENDING_REFRESH_MS : REFRESH_MS,
  });

  const several = (replicas?.length ?? 0) > 1;

  const askToConfirm = (next: PurgeTarget) => {
    setTarget(next);
    setConfirmOpen(true);
  };

  const handleConfirm = async () => {
    setRequesting(true);
    try {
      await purgeRepoCache(target === 'all' ? undefined : target.replica);
      notify('Repository cache purge requested.', { type: 'info' });
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Failed to purge the repository cache.', { type: 'error' });
    } finally {
      setRequesting(false);
      setConfirmOpen(false);
      void refetch();
    }
  };

  let scope = 'every cached GitOps clone';
  if (several) {
    scope += target === 'all' ? ' on every running replica' : ` on ${target.replica}`;
  }

  return (
    <Stack spacing={1.5} component="section" aria-labelledby="drawer-repo-cache">
      <Stack direction="row" sx={{ alignItems: 'center', justifyContent: 'space-between' }}>
        <Typography variant="subtitle2" sx={{ color: 'text.secondary' }}>
          <span id="drawer-repo-cache">Repository cache</span>
        </Typography>
        {several && (
          <Button
            size="small"
            color="warning"
            startIcon={<DeleteSweepIcon />}
            onClick={() => askToConfirm('all')}
            disabled={replicas?.every(replica => replica.purge_pending)}
          >
            Purge all
          </Button>
        )}
      </Stack>

      {!replicas && !isError && <Skeleton variant="rounded" height={44} />}
      {(isError || replicas?.length === 0) && (
        <Typography variant="body2" sx={{ color: 'text.secondary' }}>
          Volume usage is unavailable.
        </Typography>
      )}
      {!isError &&
        replicas?.map(replica => (
          <ReplicaCache
            key={replica.name}
            replica={replica}
            named={several}
            onPurge={() => askToConfirm({ replica: replica.name })}
          />
        ))}

      <Dialog
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        fullWidth
        maxWidth="xs"
        aria-labelledby="purge-dialog-title"
      >
        <DialogTitle id="purge-dialog-title" sx={{ display: 'flex', alignItems: 'center', gap: 1.5 }}>
          <DeleteSweepIcon color="warning" />
          Purge repository cache?
        </DialogTitle>
        <DialogContent>
          <DialogContentText variant="body2">
            {`This deletes ${scope}. The next write-back to each repository clones it again.`}
          </DialogContentText>
          <DialogContentText variant="body2" sx={{ mt: 1.5 }}>
            The purge is refused while a deployment with a valid credential is in progress.
          </DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmOpen(false)} color="inherit" size="small" disabled={requesting}>
            Cancel
          </Button>
          <Button
            onClick={handleConfirm}
            variant="contained"
            color="warning"
            size="small"
            autoFocus
            disabled={requesting}
          >
            Purge cache
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
