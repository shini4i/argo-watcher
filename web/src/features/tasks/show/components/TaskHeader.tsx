import { Box, Button, CircularProgress, Stack, Tooltip, Typography } from '@mui/material';
import LaunchIcon from '@mui/icons-material/Launch';
import RestoreIcon from '@mui/icons-material/Restore';
import type { TaskStatus } from '../../../../data/types';
import { StatusLabel } from '../../components/StatusLabel';
import { RollbackIndicator } from '../../components/RollbackIndicator';
import { CopyChip } from './CopyChip';

interface TaskHeaderProps {
  readonly task: TaskStatus;
  readonly subLine: string;
  readonly argoCdUrl: string | null;
  readonly showRedeploy: boolean;
  readonly redeployDisabled: boolean;
  readonly redeployTooltip: string;
  readonly redeployLoading: boolean;
  readonly onRedeploy: () => void;
}

/**
 * @description Identity and actions for the task: the app name is the title,
 * not the truncated task id, and the id becomes a copy chip for support. There
 * is exactly one re-deploy action — a "retry" would issue the same request.
 */
export const TaskHeader = ({
  task,
  subLine,
  argoCdUrl,
  showRedeploy,
  redeployDisabled,
  redeployTooltip,
  redeployLoading,
  onRedeploy,
}: TaskHeaderProps) => {
  const app = task.app ?? 'Unknown';

  return (
    <Stack
      direction={{ xs: 'column', md: 'row' }}
      spacing={2}
      sx={{ alignItems: { xs: 'flex-start', md: 'center' } }}
    >
      <Box sx={{ minWidth: 0, flexGrow: 1 }}>
        <Stack direction="row" spacing={2} sx={{ alignItems: 'center', flexWrap: 'wrap' }}>
          <Typography component="h1" sx={{ fontSize: 24, fontWeight: 500, minWidth: 0 }}>
            {app}
          </Typography>
          <StatusLabel status={task.status} />
          <RollbackIndicator isRollback={task.is_rollback} size="medium" />
        </Stack>
        <Stack direction="row" spacing={1} sx={{ alignItems: 'center', flexWrap: 'wrap', mt: 0.5 }}>
          {task.id && <CopyChip value={task.id} label="Task id" />}
          <Typography sx={{ fontSize: 13, color: 'text.secondary' }}>{subLine}</Typography>
        </Stack>
      </Box>

      <Stack direction="row" spacing={1} sx={{ flexShrink: 0 }}>
        {argoCdUrl ? (
          <Button
            component="a"
            href={argoCdUrl}
            target="_blank"
            rel="noopener noreferrer"
            variant="outlined"
            startIcon={<LaunchIcon fontSize="small" />}
          >
            Argo CD
          </Button>
        ) : (
          <Tooltip title="Argo CD URL is not configured for this environment.">
            <span>
              <Button variant="outlined" disabled startIcon={<LaunchIcon fontSize="small" />}>
                Argo CD
              </Button>
            </span>
          </Tooltip>
        )}
        {showRedeploy && (
          <Tooltip title={redeployTooltip} disableHoverListener={!redeployTooltip}>
            <span>
              <Button
                variant="contained"
                onClick={onRedeploy}
                disabled={redeployDisabled}
                startIcon={
                  redeployLoading ? <CircularProgress size={16} /> : <RestoreIcon fontSize="small" />
                }
              >
                Deploy this version again
              </Button>
            </span>
          </Tooltip>
        )}
      </Stack>
    </Stack>
  );
};
