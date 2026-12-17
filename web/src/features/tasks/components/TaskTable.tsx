import { useCallback, useEffect, type ReactNode } from 'react';
import {
  Box,
  Link,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Typography,
  useMediaQuery,
} from '@mui/material';
import { useTheme, type SxProps, type Theme } from '@mui/material/styles';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import { ButtonLink } from '../../../shared/components/links';
import type { Task } from '../../../data/types';
import { tokens } from '../../../theme/tokens';
import { AppCell, describeProject } from './AppCell';
import { DurationField } from './DurationField';
import { EmptyCell } from './EmptyCell';
import { EmptyState, EmptyStateCta } from './EmptyState';
import { ImagesCell } from './ImagesCell';
import { StatusPill } from './StatusPill';
import { TaskFailureRow } from './TaskFailureRow';
import { TimeCell } from './TimeCell';
import { useTaskListContext } from './TaskListContext';
import { summariseFailure } from '../utils/failureReason';
import { isFailedStatus, isRunningStatus, statusExplainsItself } from '../utils/statusPresentation';

/** Widest the author text may grow, in px, before the address is ellipsised. */
export const AUTHOR_MAX_WIDTH = 200;

/** Window width, in px, from which every column has its full width. */
const FULL_WIDTH_FROM = 1672;

/** Window width, in px, below which the Project column is dropped. */
const PROJECT_FROM = 1366;

/** Narrowest the table may get, in px, before it scrolls inside its own box. */
const TABLE_MIN_WIDTH = 1072;

/** Window width, in px, that fits the narrowest table, the page gutters and a scrollbar. */
const TABLE_FITS_FROM = 1106;

/** Placeholder rows shown until the first page lands. */
const SKELETON_ROWS = 5;

interface Column {
  readonly label: string;
  /** Class shared by the header and body cells; the table's sx sizes it. */
  readonly className: string;
  readonly render: (task: Task) => ReactNode;
}

const COLUMNS: readonly Column[] = [
  {
    label: 'Application',
    className: 'cell-app',
    render: task => <AppCell app={task.app} isRollback={task.is_rollback} />,
  },
  { label: 'Project', className: 'cell-project', render: task => <ProjectCell project={task.project} /> },
  { label: 'Author', className: 'cell-author', render: task => <AuthorCell author={task.author} /> },
  { label: 'Status', className: 'cell-status', render: task => <StatusPill status={task.status} /> },
  { label: 'Created', className: 'cell-created', render: task => <TimeCell ts={task.created} mode="date" /> },
  {
    label: 'Updated',
    className: 'cell-updated',
    render: task => <TimeCell ts={task.updated ?? task.created} mode="relative" />,
  },
  { label: 'Duration', className: 'cell-duration', render: task => <DurationField record={task} /> },
  { label: 'Images', className: 'cell-images', render: task => <ImagesCell images={task.images} /> },
  { label: 'Details', className: 'cell-view', render: task => <ViewButton id={task.id} /> },
];

/**
 * @description Picks the columns the window has room for. Updated goes first,
 * since Created and Duration already imply it, then Project. They are left out
 * of the markup, not hidden by CSS: the reason panel's colSpan would otherwise
 * keep their width reserved.
 * @returns the columns to render, in order
 */
const useVisibleColumns = (): readonly Column[] => {
  const { breakpoints } = useTheme();
  const hideUpdated = useMediaQuery(breakpoints.down('xl'));
  const hideProject = useMediaQuery(breakpoints.down(PROJECT_FROM));

  return COLUMNS.filter(
    ({ className }) =>
      !(hideUpdated && className === 'cell-updated') &&
      !(hideProject && className === 'cell-project'),
  );
};

interface TaskTableProps {
  /** Rows to show; ignored while `isPending`. */
  readonly tasks: readonly Task[] | undefined;
  /** True until the first page lands: placeholder rows stand in for the data. */
  readonly isPending: boolean;
  /** Whether a filter is active, which decides the empty state's wording. */
  readonly hasFilters: boolean;
  /** Clears every filter; offered when a filtered list comes back empty. */
  readonly onClearFilters: () => void;
}

/**
 * @description The task table, shared by the recent and history views. The View
 * button is the only way into a task, and a row carrying a status reason is
 * followed by an always-open panel showing it. Hovering the table pauses the
 * toolbar's auto-refresh countdown. Narrow windows get fewer columns, and the
 * narrowest scroll the table sideways inside its own box.
 */
export const TaskTable = ({ tasks, isPending, hasFilters, onClearFilters }: TaskTableProps) => {
  const columns = useVisibleColumns();

  if (!isPending && (tasks?.length ?? 0) === 0) {
    return <FilteredEmptyState hasFilters={hasFilters} onClearFilters={onClearFilters} />;
  }

  return (
    <HoverPauseBox>
      <Table size="small" sx={tableSx}>
        <TableHead>
          <TableRow>
            {columns.map(column => (
              <TableCell key={column.className} className={column.className}>
                {column.label}
              </TableCell>
            ))}
          </TableRow>
        </TableHead>
        <TableBody>
          {isPending ? (
            <SkeletonRows columns={columns} />
          ) : (
            tasks?.map(task => <TaskRow key={task.id} task={task} columns={columns} />)
          )}
        </TableBody>
      </Table>
    </HoverPauseBox>
  );
};

/**
 * @description The table's scroll box, which pauses auto-refresh while hovered.
 * Unmounting also resumes it, so render this only while there is a table to hover:
 * a box removed from under the pointer never fires `mouseleave`.
 */
const HoverPauseBox = ({ children }: { children: ReactNode }) => {
  const { pause, resume } = useTaskListContext();
  const handleEnter = useCallback(() => pause('hover'), [pause]);
  const handleLeave = useCallback(() => resume('hover'), [resume]);

  useEffect(() => () => resume('hover'), [resume]);

  return (
    <Box sx={scrollBoxSx} onMouseEnter={handleEnter} onMouseLeave={handleLeave}>
      {children}
    </Box>
  );
};

const SkeletonRows = ({ columns }: { columns: readonly Column[] }) => (
  <>
    {Array.from({ length: SKELETON_ROWS }, (_, row) => (
      <TableRow key={row} className="task-row" sx={{ opacity: 1 / (row + 1) }}>
        {columns.map(column => (
          <TableCell key={column.className} className={column.className}>
            <Skeleton variant="text" />
          </TableCell>
        ))}
      </TableRow>
    ))}
  </>
);

/**
 * @description One task row plus, when the task carries a status reason, the
 * panel row beneath it.
 */
const TaskRow = ({ task, columns }: { task: Task; columns: readonly Column[] }) => {
  // A cancelled task's pill already names its only cause, so it earns no panel.
  const summary = statusExplainsItself(task.status) ? null : summariseFailure(task.status_reason);

  return (
    <>
      <TableRow className="task-row" sx={taskRowSx(task)}>
        {columns.map(column => (
          <TableCell key={column.className} className={column.className}>
            {column.render(task)}
          </TableCell>
        ))}
      </TableRow>
      {summary && (
        <TaskFailureRow
          taskId={task.id}
          summary={summary}
          colSpan={columns.length}
          tone={isFailedStatus(task.status) ? 'error' : 'neutral'}
        />
      )}
    </>
  );
};

/** Marks a row that needs attention with a 4px edge in its status colour. */
const taskRowSx = (task: Task): SxProps<Theme> => theme => {
  const isDark = theme.palette.mode === 'dark';
  // Cells carry no bottom rule of their own; the divider lives on the row's top
  // edge, so a row and its reason panel read as one block.
  const flushCells = { '& .MuiTableCell-root': { borderBottom: 'none' } };

  if (isFailedStatus(task.status)) {
    return {
      ...flushCells,
      borderLeft: `4px solid ${isDark ? tokens.statusFailedFgDark : tokens.statusFailedFg}`,
      backgroundColor: isDark ? tokens.rowFailedBgDark : tokens.rowFailedBg,
    };
  }
  if (isRunningStatus(task.status)) {
    return {
      ...flushCells,
      borderLeft: `4px solid ${isDark ? tokens.statusRunningFgDark : tokens.statusRunningFg}`,
      backgroundColor: isDark ? tokens.rowRunningBgDark : tokens.rowRunningBg,
    };
  }
  return { ...flushCells, borderLeft: '4px solid transparent' };
};

/**
 * Scrolls the table sideways only where it cannot fit: a scroll container also
 * captures the sticky header, which then no longer sticks to the page.
 */
const scrollBoxSx: SxProps<Theme> = theme => ({
  [theme.breakpoints.down(TABLE_FITS_FROM)]: {
    overflowX: 'auto',
    // Keeps the table's width out of the page's own, which grows to fit its content.
    contain: 'inline-size',
  },
});

const tableSx: SxProps<Theme> = theme => {
  const headerBg = theme.palette.mode === 'dark' ? tokens.surface2Dark : tokens.surface2;
  const rowHover = theme.palette.mode === 'dark' ? tokens.rowHoverDark : tokens.rowHoverLight;

  return {
    // Fixed, because the always-open reason panel spans every column and its
    // nowrap headline would otherwise set the table's width under auto layout.
    tableLayout: 'fixed',
    width: '100%',
    minWidth: TABLE_MIN_WIDTH,
    '& thead .MuiTableCell-root': {
      position: 'sticky',
      top: 0,
      zIndex: 1,
      backgroundColor: headerBg,
      textTransform: 'uppercase',
      fontSize: 11,
      letterSpacing: 0.8,
      color: theme.palette.text.secondary,
      // An inset shadow, not a border — including MUI's own TableCell default:
      // border-collapse hands the border to the table, which a sticky cell
      // cannot carry, so it renders in fragments once the header sticks.
      borderBottom: 'none',
      boxShadow: `inset 0 -1px 0 ${theme.palette.divider}`,
      '&:first-of-type': { borderTopLeftRadius: theme.shape.borderRadius },
      '&:last-child': { borderTopRightRadius: theme.shape.borderRadius },
    },
    // Each row draws the divider ABOVE itself, not below: a reason panel is not
    // a .task-row, so no line falls between a row and its own panel, while the
    // next task's own top border still closes the block off.
    '& tbody .task-row': {
      borderTop: `1px solid ${theme.palette.divider}`,
      transition: theme.transitions.create('background-color', {
        duration: theme.transitions.duration.shortest,
      }),
      '&:hover': {
        backgroundColor: rowHover,
      },
      // The header rule is a shadow, which does not collapse with this border;
      // both together would stack into a 2px line.
      '&:first-of-type': {
        borderTop: 'none',
      },
    },
    // Definite widths, not min/max: a fixed layout ignores both. On a narrower window
    // Application, Project and Author have none, and share what is left.
    '& .cell-images': { width: 220 },
    [theme.breakpoints.up(FULL_WIDTH_FROM)]: {
      '& .cell-app': { width: 240 },
      '& .cell-project': { width: 220 },
      '& .cell-author': { width: AUTHOR_MAX_WIDTH },
      '& .cell-images': { width: 280 },
    },
    '& .cell-status': { width: 156 },
    '& .cell-created': {
      width: 200,
      fontVariantNumeric: 'tabular-nums',
    },
    '& .cell-updated': {
      width: 130,
      fontVariantNumeric: 'tabular-nums',
    },
    '& .cell-duration': { width: 110, fontVariantNumeric: 'tabular-nums' },
    '& .cell-view': {
      width: 96,
      textAlign: 'right',
      paddingLeft: 0,
      paddingRight: theme.spacing(1.5),
    },
  };
};

const AuthorCell = ({ author }: { author?: string | null }) => {
  if (!author) {
    return <EmptyCell />;
  }
  return (
    <Typography
      variant="body2"
      sx={{
        // A bot address such as project_1758_bot_<hash>@noreply.example.net has no
        // break opportunity, so without an explicit capped block box it sets the
        // cell's min-content width and stretches the whole table sideways.
        display: 'block',
        maxWidth: AUTHOR_MAX_WIDTH,
        fontFamily: tokens.fontMono,
        fontSize: 11.5,
        overflow: 'hidden',
        textOverflow: 'ellipsis',
        whiteSpace: 'nowrap',
      }}
      title={author}
    >
      {author}
    </Typography>
  );
};

const ProjectCell = ({ project }: { project?: string | null }) => {
  if (!project) {
    return <EmptyCell />;
  }
  const info = describeProject(project);
  if (info.isUrl && info.href) {
    return (
      <Link
        href={info.href}
        target="_blank"
        rel="noopener noreferrer"
        underline="hover"
        sx={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 0.25,
          fontFamily: tokens.fontMono,
          fontSize: 12,
          color: 'text.secondary',
          maxWidth: '100%',
        }}
      >
        <Box
          component="span"
          sx={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
        >
          {info.label}
        </Box>
        <OpenInNewIcon sx={{ fontSize: 12 }} />
      </Link>
    );
  }
  return (
    <Typography
      variant="body2"
      sx={{ fontFamily: tokens.fontMono, fontSize: 12, color: 'text.secondary' }}
      noWrap
      title={info.label}
    >
      {info.label}
    </Typography>
  );
};

/** The only way into a task from the list: the row itself does not navigate. */
const ViewButton = ({ id }: { id: string }) => (
  <ButtonLink to="/task/$id" params={{ id }} size="small" variant="outlined">
    View
  </ButtonLink>
);

/**
 * @description An empty page. Under a filter it offers "Clear filters", which
 * resets the URL and storage along with the list.
 */
const FilteredEmptyState = ({
  hasFilters,
  onClearFilters,
}: {
  hasFilters: boolean;
  onClearFilters: () => void;
}) => {
  if (!hasFilters) {
    return (
      <EmptyState
        icon="inbox"
        title="No tasks to show"
        description="Nothing matches the current view — try adjusting filters above."
      />
    );
  }

  return (
    <EmptyState
      icon="filter"
      title="No tasks match the active filters"
      description="Adjust the filters above or clear them to see every task again."
      cta={<EmptyStateCta label="Clear filters" onClick={onClearFilters} />}
    />
  );
};

export const __testing = {
  AuthorCell,
  ProjectCell,
  ViewButton,
  tableSx,
  taskRowSx,
};
