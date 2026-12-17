import { Stack, Typography } from '@mui/material';
import { RollbackIndicator } from './RollbackIndicator';

interface AppCellProps {
  readonly app: string;
  readonly isRollback?: boolean;
}

interface ProjectLinkInfo {
  readonly isUrl: boolean;
  readonly label: string;
  readonly href?: string;
}

/**
 * For a URL, `label` is host + the final path segment only — mid-path segments
 * are dropped. Anything else passes through unchanged.
 */
export const describeProject = (project: string): ProjectLinkInfo => {
  const isUrl = project.startsWith('http://') || project.startsWith('https://');
  if (!isUrl) {
    return { isUrl: false, label: project };
  }
  let stripped = project.replace(/^https?:\/\//, '');
  while (stripped.endsWith('/')) {
    stripped = stripped.slice(0, -1);
  }
  const parts = stripped.split('/').filter(Boolean);
  const host = parts[0] ?? stripped;
  const lastPath = parts.length > 1 ? (parts.at(-1) ?? '') : '';
  const label = lastPath ? `${host}/${lastPath}` : host;
  return { isUrl: true, label, href: project };
};

/**
 * @description Application name for a task row, with the rollback badge beneath
 * it. The badge describes the deployment, so it sits with the application rather
 * than in the Status cell.
 */
export const AppCell = ({ app, isRollback }: AppCellProps) => (
  <Stack spacing={0.5} sx={{ minWidth: 0, alignItems: 'flex-start' }}>
    <Typography
      sx={{ fontWeight: 500, fontSize: 14, lineHeight: '20px', maxWidth: '100%' }}
      noWrap
      title={app}
    >
      {app}
    </Typography>
    <RollbackIndicator isRollback={isRollback} />
  </Stack>
);
