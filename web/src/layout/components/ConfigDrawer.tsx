import LightModeIcon from '@mui/icons-material/LightMode';
import NightlightIcon from '@mui/icons-material/Nightlight';
import LockIcon from '@mui/icons-material/Lock';
import LockOpenIcon from '@mui/icons-material/LockOpen';
import KeyIcon from '@mui/icons-material/Key';
import DeleteSweepIcon from '@mui/icons-material/DeleteSweep';
import {
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Divider,
  Drawer,
  Stack,
  Switch,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from '@mui/material';
import { useCallback, useMemo, useState } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { usePermissions } from '../../auth/useSession';
import { useNotify } from '../../shared/providers/NotificationProvider';
import { useThemeMode } from '../../theme';
import { useDeployLock } from '../../features/deployLock/DeployLockProvider';
import { useOidcEnabled } from '../../shared/hooks/useOidcEnabled';
import { useAppTokensAvailable } from '../../shared/hooks/useAppTokensAvailable';
import { hasPrivilegedAccess } from '../../shared/utils/permissions';
import { purgeRepoCache } from '../../features/repoCache/repoCacheService';
import { RepoCacheUsageBar } from '../../features/repoCache/RepoCacheUsageBar';
import { useTimezone } from '../../shared/providers/TimezoneProvider';
import { UserBadge } from './UserBadge';

interface ConfigDrawerProps {
  open: boolean;
  onClose: () => void;
  version: string;
}

/** Copyright end year, read once at module load so rendering stays pure. */
const COPYRIGHT_YEAR = new Date().getFullYear();

export const ConfigDrawer = ({ open, onClose, version }: ConfigDrawerProps) => {
  const [lockUpdating, setLockUpdating] = useState(false);
  const [purgeConfirmOpen, setPurgeConfirmOpen] = useState(false);
  const [purging, setPurging] = useState(false);
  // Bumped after each purge attempt so the usage bar reads the volume again.
  const [cacheUsageKey, setCacheUsageKey] = useState(0);
  const { mode, toggleMode } = useThemeMode();
  const { timezone, setTimezone } = useTimezone();
  const browserZone = useMemo(() => Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'local', []);
  const notify = useNotify();
  const navigate = useNavigate();
  const { locked: deployLock, setLock, releaseLock } = useDeployLock();
  const oidcEnabled = useOidcEnabled();
  const appTokensAvailable = useAppTokensAvailable();
  const { groups, privilegedGroups } = usePermissions();

  const privileged = hasPrivilegedAccess(groups, privilegedGroups);
  // The manual toggle is only shown when OIDC auth is enabled: without an auth
  // backend the server does not expose the deploy-lock write endpoints, so there
  // is nothing to toggle (mirrors the rollback button). Default-deny while
  // oidcEnabled is unknown (null = config still loading or the request failed).
  const showLockToggle = oidcEnabled === true;
  const canToggleLock = oidcEnabled === true && privileged;
  // The token endpoints need Postgres as well as OIDC, and answer privileged
  // callers only. Where they are absent the request falls through to the HTML
  // catch-all, so an ungated entry point would show an empty list rather than fail.
  const canManageTokens = appTokensAvailable === true && privileged;
  // The purge endpoint exists only under OIDC and answers privileged callers only.
  const canPurgeCache = oidcEnabled === true && privileged;
  let lockHelperText: string | null = null;
  if (oidcEnabled === null) {
    lockHelperText = 'Checking permissions…';
  } else if (oidcEnabled === false) {
    lockHelperText = 'Manual deploy lock requires authentication.';
  } else if (!privileged) {
    lockHelperText = 'Deploy lock requires privileged access.';
  }

  const handleDeployLockToggle = useCallback(async () => {
    if (!canToggleLock) {
      return;
    }

    setLockUpdating(true);
    try {
      if (deployLock) {
        await releaseLock();
        notify('Deploy lock released.', { type: 'info' });
      } else {
        await setLock();
        notify('Deploy lock enabled.', { type: 'info' });
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : 'Failed to update deploy lock.';
      notify(message, { type: 'error' });
    } finally {
      setLockUpdating(false);
    }
  }, [canToggleLock, deployLock, notify, releaseLock, setLock]);

  const handleConfirmPurge = useCallback(async () => {
    setPurging(true);
    try {
      const removed = await purgeRepoCache();
      notify(`Repository cache purged: ${removed} cached repositories removed.`, { type: 'info' });
    } catch (err) {
      const message = err instanceof Error ? err.message : 'Failed to purge the repository cache.';
      notify(message, { type: 'error' });
    } finally {
      setPurging(false);
      setPurgeConfirmOpen(false);
      setCacheUsageKey(key => key + 1);
    }
  }, [notify]);

  const handleManageTokens = useCallback(() => {
    onClose();
    void navigate({ to: '/app-tokens' });
  }, [navigate, onClose]);

  return (
    <Drawer
      anchor="right"
      open={open}
      onClose={onClose}
      slotProps={{ paper: { sx: { width: { xs: '100%', sm: 420 }, p: { xs: 2, sm: 3 } } } }}
      aria-label="Workspace configuration drawer"
    >
      <Stack spacing={2} sx={{ height: '100%' }}>
        <Stack spacing={2} sx={{ flexGrow: 1 }}>
          <Stack
            direction="row"
            sx={{
              alignItems: 'center',
              justifyContent: 'space-between'
            }}>
            <Typography variant="h6">Workspace controls</Typography>
            <Typography variant="body2" sx={{
              color: 'text.secondary'
            }}>
              v{version}
            </Typography>
          </Stack>

          {oidcEnabled === true && <UserBadge privileged={privileged} />}

          <Stack spacing={1.5} component="section" aria-labelledby="drawer-appearance">
            <Typography variant="subtitle2" sx={{
              color: 'text.secondary'
            }}>
              <span id="drawer-appearance">Appearance</span>
            </Typography>
            <Stack
              direction="row"
              sx={{
                alignItems: 'center',
                justifyContent: 'space-between'
              }}>
              <Stack direction="row" spacing={1} sx={{
                alignItems: 'center'
              }}>
                {mode === 'light' ? <LightModeIcon fontSize="small" /> : <NightlightIcon fontSize="small" />}
                <Typography variant="body2">Theme mode</Typography>
              </Stack>
              <Button variant="outlined" size="small" onClick={toggleMode}>
                Switch to {mode === 'light' ? 'dark' : 'light'}
              </Button>
            </Stack>
            <Stack
              direction="row"
              sx={{
                alignItems: 'center',
                justifyContent: 'space-between'
              }}>
              <Stack direction="row" spacing={1} sx={{
                alignItems: 'center'
              }}>
                <Typography variant="body2">Timezone</Typography>
              </Stack>
              <ToggleButtonGroup
                size="small"
                exclusive
                value={timezone}
                onChange={(_event, value) => value && setTimezone(value)}
                aria-label="Timezone selection"
              >
                <ToggleButton value="local">Local ({browserZone})</ToggleButton>
                <ToggleButton value="utc">UTC</ToggleButton>
              </ToggleButtonGroup>
            </Stack>
          </Stack>

          <Divider />

          <Stack spacing={1.5} component="section" aria-labelledby="drawer-lock">
            <Typography variant="subtitle2" sx={{
              color: 'text.secondary'
            }}>
              <span id="drawer-lock">Deploy lock</span>
            </Typography>
            <Stack
              direction="row"
              sx={{
                alignItems: 'center',
                justifyContent: 'space-between'
              }}>
              <Stack direction="row" spacing={1} sx={{
                alignItems: 'center'
              }}>
                {deployLock ? <LockIcon fontSize="small" /> : <LockOpenIcon fontSize="small" />}
                <Typography variant="body2">
                  {deployLock ? 'Lock engaged' : 'Lock released'}
                </Typography>
              </Stack>
              {showLockToggle && (
                <Switch
                  checked={deployLock}
                  onChange={handleDeployLockToggle}
                  disabled={!canToggleLock || lockUpdating}
                  slotProps={{ input: { 'aria-label': 'Toggle deploy lock' } }}
                />
              )}
            </Stack>
            {lockHelperText && (
              <Typography variant="body2" sx={{
                color: 'text.secondary'
              }}>
                {lockHelperText}
              </Typography>
            )}
          </Stack>

          {canManageTokens && (
            <>
              <Divider />

              <Stack spacing={1.5} component="section" aria-labelledby="drawer-tokens">
                <Typography variant="subtitle2" sx={{
                  color: 'text.secondary'
                }}>
                  <span id="drawer-tokens">Deploy tokens</span>
                </Typography>
                <Stack
                  direction="row"
                  sx={{
                    alignItems: 'center',
                    justifyContent: 'space-between'
                  }}>
                  <Stack direction="row" spacing={1} sx={{
                    alignItems: 'center'
                  }}>
                    <KeyIcon fontSize="small" />
                    <Typography variant="body2">Issue and revoke</Typography>
                  </Stack>
                  <Button variant="outlined" size="small" onClick={handleManageTokens}>
                    Manage
                  </Button>
                </Stack>
              </Stack>
            </>
          )}

          {canPurgeCache && (
            <>
              <Divider />

              <Stack spacing={1.5} component="section" aria-labelledby="drawer-repo-cache">
                <Typography variant="subtitle2" sx={{
                  color: 'text.secondary'
                }}>
                  <span id="drawer-repo-cache">Repository cache</span>
                </Typography>
                <RepoCacheUsageBar refreshKey={cacheUsageKey} />
                <Stack
                  direction="row"
                  sx={{
                    alignItems: 'center',
                    justifyContent: 'space-between'
                  }}>
                  <Stack direction="row" spacing={1} sx={{
                    alignItems: 'center'
                  }}>
                    <DeleteSweepIcon fontSize="small" />
                    <Typography variant="body2">Delete cached GitOps clones</Typography>
                  </Stack>
                  <Button
                    variant="outlined"
                    size="small"
                    color="warning"
                    onClick={() => setPurgeConfirmOpen(true)}
                    disabled={purging}
                  >
                    Purge
                  </Button>
                </Stack>
              </Stack>
            </>
          )}
        </Stack>

        <Dialog
          open={purgeConfirmOpen}
          onClose={() => setPurgeConfirmOpen(false)}
          fullWidth
          maxWidth="xs"
          aria-labelledby="purge-dialog-title"
        >
          <DialogTitle
            id="purge-dialog-title"
            sx={{ display: 'flex', alignItems: 'center', gap: 1.5 }}
          >
            <DeleteSweepIcon color="warning" />
            Purge repository cache?
          </DialogTitle>
          <DialogContent>
            <DialogContentText variant="body2">
              This deletes every cached GitOps clone on this replica. The next write-back to each
              repository clones it again.
            </DialogContentText>
            <DialogContentText variant="body2" sx={{ mt: 1.5 }}>
              The purge is refused while a deployment with a valid credential is in progress.
            </DialogContentText>
          </DialogContent>
          <DialogActions>
            <Button
              onClick={() => setPurgeConfirmOpen(false)}
              color="inherit"
              size="small"
              disabled={purging}
            >
              Cancel
            </Button>
            <Button
              onClick={handleConfirmPurge}
              variant="contained"
              color="warning"
              size="small"
              autoFocus
              disabled={purging}
            >
              Purge cache
            </Button>
          </DialogActions>
        </Dialog>

        <Box
          sx={{
            mt: 'auto',
            pt: 1.5,
            borderTop: theme => `1px solid ${theme.palette.divider}`,
            textAlign: 'center',
          }}
        >
          <Typography variant="caption" sx={{
            color: 'text.secondary'
          }}>
            © 2022 - {COPYRIGHT_YEAR} Vadim Gedz
          </Typography>
        </Box>
      </Stack>
    </Drawer>
  );
};
