import { render } from '@testing-library/react';
import type { ReactElement, ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { RecentTasksList } from './RecentTasksList';

const {
  layoutCalls,
  TaskListLayoutMock,
  RecentTasksToolbarMock,
  EmptyStateMock,
  TasksDatagridMock,
  PaginationMock,
} = vi.hoisted(() => {
  const layoutCallsInternal: Array<Record<string, unknown>> = [];

  const taskListLayout = (props: Record<string, unknown>) => {
    layoutCallsInternal.push(props);
    return <div data-testid="recent-task-layout">{props.children as ReactNode}</div>;
  };

  const toolbar = ({ storageKey }: { storageKey: string }) => (
    <div data-testid="recent-toolbar" data-storage={storageKey} />
  );

  const emptyState = (props: Record<string, unknown>) => (
    <div data-testid="recent-empty-state" {...props} />
  );

  const datagrid = () => <div data-testid="recent-datagrid" />;

  const pagination = ({ rowsPerPageOptions }: { rowsPerPageOptions: number[] }) => (
    <div data-testid="recent-pagination" data-rows={rowsPerPageOptions.join(',')} />
  );

  return {
    layoutCalls: layoutCallsInternal,
    TaskListLayoutMock: taskListLayout,
    RecentTasksToolbarMock: toolbar,
    EmptyStateMock: emptyState,
    TasksDatagridMock: datagrid,
    PaginationMock: pagination,
  };
});

vi.mock('react-admin', () => ({
  Pagination: PaginationMock,
}));

vi.mock('../../auth/useSession', () => ({
  useIdentity: () => ({ identity: { id: 'user-1', email: 'jane@example.com' }, isPending: false }),
}));

vi.mock('./components/TaskListLayout', () => ({
  TaskListLayout: TaskListLayoutMock,
}));

vi.mock('./components/RecentTasksToolbar', () => ({
  RecentTasksToolbar: RecentTasksToolbarMock,
}));

vi.mock('./components/EmptyState', () => ({
  EmptyState: EmptyStateMock,
}));

vi.mock('./components/TasksDatagrid', () => ({
  TasksDatagrid: TasksDatagridMock,
}));

const lastLayoutProps = () => layoutCalls.at(-1)!;

describe('RecentTasksList', () => {
  beforeEach(() => {
    layoutCalls.length = 0;
    document.title = 'Original recent title';
  });

  it('configures the list layout, toolbar, and placeholder', () => {
    const { unmount } = render(<RecentTasksList />);

    expect(document.title).toBe('Recent Tasks — Argo Watcher');

    const props = lastLayoutProps() as {
      perPageStorageKey: string;
      defaultPerPage: number;
      header: ReactElement;
      listProps: { pagination?: ReactElement; storeKey?: string };
      emptyComponent: ReactElement;
    };

    expect(props.perPageStorageKey).toBe('recentTasks.perPage');
    expect(props.defaultPerPage).toBe(25);

    const headerNode = props.header as ReactElement<Record<string, unknown>>;
    expect(headerNode.type).toBe(RecentTasksToolbarMock);
    expect(headerNode.props.storageKey).toBe('recentTasks');

    // The pagination slot now also carries the keyboard-shortcut hint, so the
    // page-size options live inside it rather than on the slot element itself.
    const { getByTestId } = render(props.listProps.pagination!);
    expect(getByTestId('recent-pagination').dataset.rows).toBe('10,25,50,100');
    expect(props.listProps.storeKey).toBe('recentTasks');

    const emptyComponent = props.emptyComponent as ReactElement<Record<string, unknown>>;
    expect(emptyComponent.type).toBe(EmptyStateMock);
    expect(emptyComponent.props.icon).toBe('inbox');
    expect(emptyComponent.props.title).toMatch(/No recent tasks/i);
    expect(emptyComponent.props.description).toMatch(/Kick off a deployment/i);

    unmount();
    expect(document.title).toBe('Original recent title');
  });
});
