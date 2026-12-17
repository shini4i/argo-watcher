import { type ChangeEvent, type MouseEvent, type ReactNode } from 'react';
import {
  Box,
  Card,
  Pagination,
  Stack,
  TablePagination,
  Toolbar,
  useMediaQuery,
  type TablePaginationActionsProps,
} from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { tokens } from '../../../theme/tokens';
import { describeReadFailure } from '../../../data/readFailure';
import type { TaskListQueryFilter } from '../../../data/tasks';
import { useRefreshTaskLists, type TaskListResult } from '../useTaskList';
import { EmptyState, EmptyStateCta } from './EmptyState';
import { TaskListProvider } from './TaskListContext';
import { TaskTable } from './TaskTable';

const ROWS_PER_PAGE_OPTIONS = [10, 25, 50, 100];

interface TaskListViewProps {
  readonly list: TaskListResult;
  /** The filter the list reads under; any key in it counts as an active filter. */
  readonly filter: TaskListQueryFilter;
  readonly onClearFilters: () => void;
  /** The toolbar above the table. */
  readonly header: ReactNode;
  /** Shown instead of the table when the unfiltered list is empty. */
  readonly emptyComponent: ReactNode;
  /** Shares the pagination row, on its left. */
  readonly footerStart?: ReactNode;
}

/**
 * @description The shell shared by the Recent and History lists: toolbar,
 * table, and pagination below the card. A failed read shows the error with a
 * Retry, never the empty state; the rows already on screen stay through a
 * failed refresh.
 */
export const TaskListView = ({
  list,
  filter,
  onClearFilters,
  header,
  emptyComponent,
  footerStart,
}: TaskListViewProps) => {
  const hasFilters = Object.keys(filter).length > 0;
  const pagination = <TaskPagination list={list} />;

  return (
    <TaskListProvider>
      <Box sx={{ display: 'flex', flexDirection: 'column', flex: '1 1 auto', mt: { xs: 2, lg: 3 } }}>
        <Card
          sx={theme => ({
            position: 'relative',
            // Not `hidden`, which would keep the table header from sticking to the page.
            overflow: 'clip',
            borderRadius: `${tokens.radiusLg}px`,
            // A ring, not a border, which would take 2px from the table.
            boxShadow: `0 0 0 1px ${theme.palette.divider}`,
          })}
        >
          <Stack sx={{ px: 2, py: 1, width: '100%' }} spacing={0.5}>
            <Box sx={{ width: '100%' }}>{header}</Box>
          </Stack>
          <ListBody
            list={list}
            hasFilters={hasFilters}
            onClearFilters={onClearFilters}
            emptyComponent={emptyComponent}
          />
        </Card>
        {footerStart ? (
          <Stack
            direction={{ xs: 'column', sm: 'row' }}
            sx={{ alignItems: 'center', justifyContent: 'space-between', px: 2, width: '100%' }}
          >
            {footerStart}
            <Box>{pagination}</Box>
          </Stack>
        ) : (
          pagination
        )}
      </Box>
    </TaskListProvider>
  );
};

const ListBody = ({
  list,
  hasFilters,
  onClearFilters,
  emptyComponent,
}: {
  list: TaskListResult;
  hasFilters: boolean;
  onClearFilters: () => void;
  emptyComponent: ReactNode;
}) => {
  // Retry reloads the status counts too, or the pills would stay stuck on the
  // failed fetch while the table recovered.
  const refresh = useRefreshTaskLists();
  const { data, total, isPending, error } = list;

  if (error && !data?.length) {
    const failure = describeReadFailure(error);
    return (
      <EmptyState
        icon="error"
        title={failure.title}
        description={failure.detail}
        hint={failure.hint}
        cta={<EmptyStateCta label="Retry" onClick={refresh} />}
      />
    );
  }

  if (!isPending && total === 0 && !hasFilters) {
    return <>{emptyComponent}</>;
  }

  return (
    <TaskTable
      tasks={data}
      isPending={isPending}
      hasFilters={hasFilters}
      onClearFilters={onClearFilters}
    />
  );
};

/** Numbered page buttons in place of TablePagination's bare arrows. */
const PageButtons = ({
  className,
  count,
  page,
  rowsPerPage,
  onPageChange,
}: TablePaginationActionsProps) => {
  const pages = Math.ceil(count / rowsPerPage);
  // `className` carries TablePagination's own spacing for its actions slot.
  if (pages === 1) {
    return <Box className={className} sx={{ flexShrink: 0 }} />;
  }
  return (
    <Box className={className} sx={{ flexShrink: 0 }}>
      <Pagination
        size="small"
        count={pages}
        page={page + 1}
        onChange={(event, next) => onPageChange(event as MouseEvent<HTMLButtonElement>, next - 1)}
      />
    </Box>
  );
};

/**
 * @description Page controls. A dense bar holds their place until the first
 * page lands, and nothing shows for an empty list. Narrow screens drop the
 * page-size picker and the numbered buttons.
 */
const TaskPagination = ({ list }: { list: TaskListResult }) => {
  const theme = useTheme();
  const isSmall = useMediaQuery(theme.breakpoints.down('md'));
  const { isPending, total, page, perPage, setPage, setPerPage } = list;

  if (isPending) {
    return <Toolbar variant="dense" />;
  }
  if (!total) {
    return null;
  }

  return (
    <TablePagination
      component="span"
      count={total}
      page={page - 1}
      rowsPerPage={perPage}
      onPageChange={(_event, next) => setPage(next + 1)}
      onRowsPerPageChange={(event: ChangeEvent<HTMLInputElement>) =>
        setPerPage(Number(event.target.value))
      }
      rowsPerPageOptions={isSmall ? [] : ROWS_PER_PAGE_OPTIONS}
      ActionsComponent={isSmall ? undefined : PageButtons}
      labelRowsPerPage="Rows per page"
      labelDisplayedRows={({ from, to, count }) => `${from}-${to} of ${count}`}
    />
  );
};
