import type { AlertColor } from '@mui/material/Alert';
import type { ChipProps } from '@mui/material/Chip';
import { tokens } from '../../../theme/tokens';

export interface TaskStatusPresentation {
  readonly label: string;
  readonly displayLabel: string;
  readonly chipColor: ChipProps['color'];
  readonly timelineDotColor: 'default' | 'primary' | 'secondary' | 'error' | 'info' | 'success' | 'warning';
  readonly reasonSeverity: AlertColor;
  /** Colour of the status lamp, in the light and the dark theme. */
  readonly lamp: string;
  readonly lampDark: string;
}

const DEFAULT_PRESENTATION: TaskStatusPresentation = {
  label: 'Unknown',
  displayLabel: 'Unknown',
  chipColor: 'default',
  timelineDotColor: 'default',
  reasonSeverity: 'info',
  lamp: tokens.statusInfoFg,
  lampDark: tokens.statusInfoFgDark,
};

/**
 * A status without its own entry is echoed as its label. Its lamp is neutral
 * unless the status counts as a failure.
 */
export const describeTaskStatus = (status?: string | null): TaskStatusPresentation => {
  if (!status) {
    return DEFAULT_PRESENTATION;
  }

  switch (status) {
    case 'deployed':
      return {
        label: 'Deployed',
        displayLabel: 'Deployed',
        chipColor: 'success',
        timelineDotColor: 'success',
        reasonSeverity: 'success',
        lamp: tokens.statusDeployedFg,
        lampDark: tokens.statusDeployedFgDark,
      };
    case 'failed':
      return {
        label: 'Failed',
        displayLabel: 'Failed',
        chipColor: 'error',
        timelineDotColor: 'error',
        reasonSeverity: 'error',
        lamp: tokens.statusFailedFg,
        lampDark: tokens.statusFailedFgDark,
      };
    case 'aborted':
      return {
        label: 'Aborted',
        displayLabel: 'Aborted',
        chipColor: 'error',
        timelineDotColor: 'error',
        reasonSeverity: 'error',
        lamp: tokens.statusFailedFg,
        lampDark: tokens.statusFailedFgDark,
      };
    case 'in progress':
      return {
        label: 'In Progress',
        displayLabel: 'Running',
        chipColor: 'warning',
        timelineDotColor: 'warning',
        reasonSeverity: 'warning',
        lamp: tokens.statusRunningFg,
        lampDark: tokens.statusRunningFgDark,
      };
    case 'cancelled':
      return {
        label: 'Cancelled',
        displayLabel: 'Cancelled',
        chipColor: 'default',
        timelineDotColor: 'default',
        reasonSeverity: 'info',
        lamp: tokens.statusInfoFg,
        lampDark: tokens.statusInfoFgDark,
      };
    case 'app not found':
      return {
        label: 'App Not Found',
        displayLabel: 'Not found',
        chipColor: 'default',
        timelineDotColor: 'info',
        reasonSeverity: 'info',
        lamp: tokens.statusInfoFg,
        lampDark: tokens.statusInfoFgDark,
      };
    default:
      return {
        label: status,
        displayLabel: status,
        chipColor: 'default',
        timelineDotColor: 'default',
        reasonSeverity: 'info',
        lamp: isFailedStatus(status) ? tokens.statusFailedFg : tokens.statusInfoFg,
        lampDark: isFailedStatus(status) ? tokens.statusFailedFgDark : tokens.statusInfoFgDark,
      };
  }
};

/** Statuses whose task never left the watcher successfully. */
const FAILED_STATUSES: ReadonlySet<string> = new Set([
  'failed',
  'aborted',
  'argocd is unavailable',
  'cannot connect to database',
  'failed to login to argocd',
]);

export const isFailedStatus = (status?: string | null): boolean =>
  Boolean(status) && FAILED_STATUSES.has(status!);

export const isRunningStatus = (status?: string | null): boolean => status === 'in progress';

/** Statuses with exactly one cause, which the label already names in full. */
const SELF_EXPLANATORY_STATUSES: ReadonlySet<string> = new Set(['cancelled']);

/**
 * @description Whether the status label already conveys the task's single cause,
 * so the list can withhold a reason panel that would only repeat it.
 * @param status the task's status
 * @returns true for a status the label fully explains on its own
 */
export const statusExplainsItself = (status?: string | null): boolean =>
  SELF_EXPLANATORY_STATUSES.has(status ?? '');
