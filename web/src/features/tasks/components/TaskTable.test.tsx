import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { TestRouter, routerReady } from '../../../test/TestRouter';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createTheme } from '@mui/material/styles';
import type { Task } from '../../../data/types';
import { tokens } from '../../../theme/tokens';
import { AUTHOR_MAX_WIDTH, TaskTable, __testing } from './TaskTable';
import { TaskListProvider, useTaskListContext } from './TaskListContext';

// The failure panel's Copy button reaches for it through useCopyToClipboard.
vi.mock('../../../shared/providers/NotificationProvider', () => ({ useNotify: () => vi.fn() }));

const task = (overrides: Partial<Task>): Task => ({
  id: 'task-1',
  app: 'checkout-api',
  author: 'jane@example.com',
  project: 'acme/checkout',
  created: 1_780_000_000,
  updated: 1_780_000_060,
  images: [{ image: 'acme/checkout', tag: 'v1' }],
  status: 'deployed',
  ...overrides,
});

const FAILED = task({
  id: 'failed-task',
  app: 'payments-worker',
  status: 'failed',
  status_reason:
    'Application deployment failed. Rollout status is not available\n\nSync operation phase: Failed\nSync operation message: one or more objects failed to apply',
});

const CANCELLED = task({
  id: 'cancelled-task',
  app: 'cart',
  status: 'cancelled',
  status_reason: 'Cancelled by lee@example.com',
});

const CLEAN = task({ id: 'clean-task', app: 'billing', status: 'deployed' });

const ROLLBACK = task({ id: 'rollback-task', app: 'search', is_rollback: true });

const ReasonsProbe = () => {
  const ctx = useTaskListContext();
  return <span data-testid="reasons">{Array.from(ctx.state.pausedReasons).join(',')}</span>;
};

const renderInRouter = async (ui: ReactNode) => {
  const view = render(
    <TestRouter>
      <TaskListProvider>
        <ReasonsProbe />
        {ui}
      </TaskListProvider>
    </TestRouter>,
  );
  await routerReady();
  return view;
};

const renderTable = async (
  tasks: Task[] | undefined,
  { isPending = false, hasFilters = false, onClearFilters = () => {} } = {},
) =>
  await renderInRouter(
    <TaskTable
      tasks={tasks}
      isPending={isPending}
      hasFilters={hasFilters}
      onClearFilters={onClearFilters}
    />,
  );

/** The panel row is the only one rendering a single spanning cell. */
const panelRows = () =>
  screen
    .getAllByRole('row')
    .filter(row => row.querySelectorAll('td').length === 1 && row.querySelector('td[colspan]'));

const rowOf = (app: string) => screen.getAllByRole('row').find(row => within(row).queryByText(app))!;

/** Answers the `max-width` queries the table makes as a window of `width` px would. */
const stubWindowWidth = (width: number) =>
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: width <= Number(/max-width:\s*([\d.]+)px/.exec(query)?.[1]),
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));

describe('TaskTable', () => {
  beforeEach(() => stubWindowWidth(1920));
  afterEach(() => vi.unstubAllGlobals());

  it('renders the full column set, with Project on its own', async () => {
    await renderTable([CLEAN]);

    const headers = screen.getAllByRole('columnheader').map(cell => cell.textContent?.trim());
    expect(headers).toEqual([
      'Application',
      'Project',
      'Author',
      'Status',
      'Created',
      'Updated',
      'Duration',
      'Images',
      'Details',
    ]);
    expect(screen.getByText('acme/checkout')).toBeInTheDocument();
  });

  // The backend has no sort parameter, so a clickable header would reorder
  // nothing while looking like it did.
  it('offers no sortable column header', async () => {
    await renderTable([FAILED, CLEAN]);

    for (const header of screen.getAllByRole('columnheader')) {
      expect(within(header).queryByRole('button')).toBeNull();
    }
  });

  it('leaves the row inert — the View button is the only link in it', async () => {
    await renderTable([CLEAN]);

    const links = within(rowOf('billing')).getAllByRole('link');
    expect(links).toHaveLength(1);
    expect(links[0]).toHaveAccessibleName('View');
  });

  it('renders a reason panel per task whose reason adds something', async () => {
    await renderTable([FAILED, CANCELLED, CLEAN]);

    // Cancelled has one cause, so its reason only restates the status label.
    expect(panelRows()).toHaveLength(1);
    expect(
      screen.getByText('Application deployment failed. Rollout status is not available'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Cancelled by lee@example.com')).toBeNull();
  });

  it('tints the panel only when the task failed', async () => {
    await renderTable([FAILED, task({ id: 'done', status: 'deployed', status_reason: 'Synced late' })]);

    const [failed, settled] = panelRows().map(row => row.querySelector('td')!);
    expect(failed).toHaveStyle({ backgroundColor: tokens.rowFailedBg });
    expect(settled).not.toHaveStyle({ backgroundColor: tokens.rowFailedBg });
  });

  it('renders no panel for a task without a status_reason', async () => {
    await renderTable([CLEAN]);
    expect(panelRows()).toHaveLength(0);
  });

  it('places the panel directly beneath its own task row', async () => {
    await renderTable([FAILED, CLEAN]);

    const rows = screen.getAllByRole('row');
    expect(rows[rows.indexOf(rowOf('payments-worker')) + 1]).toBe(panelRows()[0]);
  });

  // Queried from the header rather than hardcoded, so the assertion tracks the
  // column set instead of pinning today's count.
  it('spans the panel across every rendered column', async () => {
    await renderTable([FAILED]);

    const headerCells = screen.getAllByRole('columnheader').length;
    expect(headerCells).toBeGreaterThan(1);
    expect(panelRows()[0].querySelector('td')).toHaveAttribute('colspan', String(headerCells));
  });

  describe('on a narrower window', () => {
    it.each([
      { width: 1536, dropped: [] },
      { width: 1535, dropped: ['Updated'] },
      { width: 1366, dropped: ['Updated'] },
      { width: 1365, dropped: ['Project', 'Updated'] },
    ])('drops $dropped at $width px, and the panel spans the rest', async ({ width, dropped }) => {
      stubWindowWidth(width);
      await renderTable([FAILED]);

      const headers = screen.getAllByRole('columnheader').map(cell => cell.textContent);
      expect(headers).toHaveLength(9 - dropped.length);
      for (const label of dropped) {
        expect(headers).not.toContain(label);
      }
      expect(rowOf('payments-worker').querySelectorAll('td')).toHaveLength(headers.length);
      expect(panelRows()[0].querySelector('td')).toHaveAttribute('colspan', String(headers.length));
    });

    it('gives the placeholder rows the same columns as the header', async () => {
      stubWindowWidth(1365);
      await renderTable(undefined, { isPending: true });

      const [header, ...rows] = screen.getAllByRole('row');
      expect(header.children).toHaveLength(7);
      for (const row of rows) {
        expect(row.children).toHaveLength(7);
      }
    });
  });

  it('offers the drill-down link from the panel, pointing at its own task', async () => {
    await renderTable([FAILED]);

    expect(screen.getByRole('link', { name: 'Full reason' })).toHaveAttribute(
      'href',
      '/task/failed-task',
    );
  });

  it('shows Created as an absolute date and Updated as a relative one', async () => {
    await renderTable([CLEAN]);

    const row = rowOf('billing');
    // The two columns divide the labour; swapping their modes reads as a bug.
    expect(row.querySelector('td.cell-created')!.textContent).toMatch(/\d{4}/);
    expect(row.querySelector('td.cell-updated')!.textContent).toMatch(/ago|just now/i);
    expect(row.querySelector('td.cell-updated')!.textContent).not.toMatch(/\d{4}/);
  });

  it('flags a rollback in the application cell, not the status cell', async () => {
    await renderTable([ROLLBACK]);

    const row = rowOf('search');
    // The chip qualifies the deployment, so it travels with the app name.
    expect(row.querySelector('td.cell-app')).toHaveTextContent('Rollback');
    expect(row.querySelector('td.cell-status')).not.toHaveTextContent('Rollback');
  });

  it('shows placeholder rows while the first page loads', async () => {
    await renderTable(undefined, { isPending: true });

    expect(screen.getByRole('table')).toBeInTheDocument();
    expect(screen.getAllByRole('columnheader')).toHaveLength(9);
    expect(screen.queryAllByRole('link', { name: 'View' })).toHaveLength(0);
  });

  it('pauses auto-refresh while the cursor is over the table', async () => {
    await renderTable([CLEAN]);

    const wrapper = screen.getByRole('table').parentElement!;
    expect(screen.getByTestId('reasons').textContent).toBe('');

    fireEvent.mouseEnter(wrapper);
    expect(screen.getByTestId('reasons').textContent).toBe('hover');

    fireEvent.mouseLeave(wrapper);
    expect(screen.getByTestId('reasons').textContent).toBe('');
  });

  it('resumes auto-refresh when the table empties under the cursor', async () => {
    const ui = (tasks: Task[]) => (
      <TestRouter>
        <TaskListProvider>
          <ReasonsProbe />
          <TaskTable tasks={tasks} isPending={false} hasFilters onClearFilters={() => {}} />
        </TaskListProvider>
      </TestRouter>
    );
    const { rerender } = render(ui([CLEAN]));
    await routerReady();
    fireEvent.mouseEnter(screen.getByRole('table').parentElement!);
    expect(screen.getByTestId('reasons').textContent).toBe('hover');

    rerender(ui([]));

    await waitFor(() => expect(screen.queryByRole('table')).toBeNull());
    expect(screen.getByTestId('reasons').textContent).toBe('');
  });

  it('adds no pause reason for the failure panel — it is always open, not expanded', async () => {
    await renderTable([FAILED]);
    expect(screen.getByTestId('reasons').textContent).toBe('');
  });

  describe('empty page', () => {
    it('treats missing rows as an empty page once loading is over', async () => {
      await renderTable(undefined);

      expect(screen.getByText('No tasks to show')).toBeInTheDocument();
      expect(screen.queryByRole('table')).toBeNull();
    });

    it('says nothing matches the view when no filter is active', async () => {
      await renderTable([]);

      expect(screen.getByText('No tasks to show')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
      expect(screen.queryByRole('table')).toBeNull();
    });

    it('offers the clear-filters CTA once a filter is narrowing the list', async () => {
      const onClearFilters = vi.fn();
      await renderTable([], { hasFilters: true, onClearFilters });

      expect(screen.getByText('No tasks match the active filters')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
      expect(onClearFilters).toHaveBeenCalledTimes(1);
    });
  });

  describe('tableSx', () => {
    const { tableSx } = __testing;
    const resolve = (mode: 'light' | 'dark') => {
      const theme = createTheme({ palette: { mode } });
      const factory = tableSx as (theme: unknown) => Record<string, Record<string, unknown>>;
      return { sx: factory(theme), divider: theme.palette.divider };
    };

    it('paints the header rule as an inset shadow, never as a collapsed border', () => {
      const { sx, divider } = resolve('dark');
      const header = sx['& thead .MuiTableCell-root'];
      // A collapsed border belongs to the table, not the cell, so a sticky
      // header cannot carry it and the rule renders in fragments once stuck.
      expect(header.position).toBe('sticky');
      expect(header.borderBottom).toBe('none');
      expect(header.boxShadow).toBe(`inset 0 -1px 0 ${divider}`);
    });

    it('scopes the row rule to the body, which the header row is not part of', () => {
      const { sx } = resolve('light');
      expect(sx['& .task-row']).toBeUndefined();
      expect(sx['& tbody .task-row']).toBeDefined();
    });

    it('drops the first row top border so it does not stack with the shadow', () => {
      const row = resolve('light').sx['& tbody .task-row'];
      expect(row['&:first-of-type']).toEqual({ borderTop: 'none' });
    });

    it('tints the row hover per theme', () => {
      const hover = (mode: 'light' | 'dark') =>
        (resolve(mode).sx['& tbody .task-row']['&:hover'] as Record<string, string>)
          .backgroundColor;
      expect(hover('light')).toBe(tokens.rowHoverLight);
      expect(hover('dark')).toBe(tokens.rowHoverDark);
    });
  });

  describe('taskRowSx', () => {
    const { taskRowSx } = __testing;
    const resolve = (record: Task, mode: 'light' | 'dark' = 'light') => {
      const factory = taskRowSx(record) as (theme: unknown) => Record<string, string>;
      return factory(createTheme({ palette: { mode } }));
    };

    it('marks a failed row with the failed edge and tint', () => {
      const style = resolve({ ...CLEAN, status: 'failed' });
      expect(style.borderLeft).toBe(`4px solid ${tokens.statusFailedFg}`);
      expect(style.backgroundColor).toBe(tokens.rowFailedBg);
    });

    it('treats an aborted task as failed — the deployment did not land', () => {
      expect(resolve({ ...CLEAN, status: 'aborted' }).borderLeft).toBe(
        `4px solid ${tokens.statusFailedFg}`,
      );
    });

    it('marks a running row with the running edge and tint', () => {
      const style = resolve({ ...CLEAN, status: 'in progress' });
      expect(style.borderLeft).toBe(`4px solid ${tokens.statusRunningFg}`);
      expect(style.backgroundColor).toBe(tokens.rowRunningBg);
    });

    it('uses the dark edge and tint under the dark theme', () => {
      const failed = resolve({ ...CLEAN, status: 'failed' }, 'dark');
      expect(failed.borderLeft).toBe(`4px solid ${tokens.statusFailedFgDark}`);
      expect(failed.backgroundColor).toBe(tokens.rowFailedBgDark);

      const running = resolve({ ...CLEAN, status: 'in progress' }, 'dark');
      expect(running.borderLeft).toBe(`4px solid ${tokens.statusRunningFgDark}`);
      expect(running.backgroundColor).toBe(tokens.rowRunningBgDark);
    });

    it('keeps a transparent edge on a settled row so widths never shift', () => {
      expect(resolve({ ...CLEAN, status: 'deployed' }).borderLeft).toBe('4px solid transparent');
    });
  });

  describe('AuthorCell', () => {
    const { AuthorCell } = __testing;

    it('renders an em-dash placeholder when the author is empty', () => {
      render(<AuthorCell author="" />);
      expect(screen.getByText('—')).toBeInTheDocument();
    });

    it('caps a long author at a fixed width and keeps the full value in the tooltip', () => {
      const author = 'project_1758_bot_062d75c8b91e27fa4e5bb374cd9c1c39@noreply.example.net';
      render(<AuthorCell author={author} />);

      const cell = screen.getByText(author);
      expect(cell).toHaveStyle({
        // Without an explicit block box the unbreakable address sets the cell's
        // min-content width and stretches the whole table.
        display: 'block',
        maxWidth: `${AUTHOR_MAX_WIDTH}px`,
        overflow: 'hidden',
        textOverflow: 'ellipsis',
        whiteSpace: 'nowrap',
      });
      expect(cell).toHaveAttribute('title', author);
    });
  });

  describe('ProjectCell', () => {
    const { ProjectCell } = __testing;

    it('renders an em-dash placeholder when project is empty', () => {
      render(<ProjectCell project={null} />);
      expect(screen.getByText('—')).toBeInTheDocument();
    });

    it('renders plain projects as monospace text', () => {
      render(<ProjectCell project="infra/prod" />);
      expect(screen.getByText('infra/prod')).toBeInTheDocument();
      expect(screen.queryByRole('link')).toBeNull();
    });

    it('renders URL projects as external links', () => {
      render(<ProjectCell project="https://github.com/org/repo/" />);
      const link = screen.getByRole('link');
      expect(link).toHaveAttribute('href', 'https://github.com/org/repo/');
      expect(link).toHaveAttribute('target', '_blank');
      expect(link).toHaveAttribute('rel', expect.stringContaining('noopener'));
    });
  });

  describe('ViewButton', () => {
    const { ViewButton } = __testing;

    it('navigates to the task detail page', async () => {
      await renderInRouter(<ViewButton id="task-42" />);
      expect(screen.getByRole('link', { name: /view/i })).toHaveAttribute('href', '/task/task-42');
    });

    it('escapes an id that would otherwise break out of the path', async () => {
      await renderInRouter(<ViewButton id="a/b?c" />);
      expect(screen.getByRole('link', { name: /view/i })).toHaveAttribute('href', '/task/a%2Fb%3Fc');
    });
  });
});
