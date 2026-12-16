import { useEffect } from 'react';
import { useIdentity } from '../../auth/useSession';
import { RecentTasksToolbar, useRecentTaskFilters } from './components/RecentTasksToolbar';
import { TaskListView } from './components/TaskListView';
import { EmptyState } from './components/EmptyState';
import { ShortcutHint } from './components/ShortcutHint';
import { useTaskList } from './useTaskList';

const STORAGE_KEY = 'recentTasks';
const STORAGE_KEY_PER_PAGE = 'recentTasks.perPage';
const DEFAULT_PER_PAGE = 25;

/** Routed at `/` and `/tasks`. */
export const RecentTasksList = () => {
  const { identity } = useIdentity();
  const filters = useRecentTaskFilters(STORAGE_KEY);
  const list = useTaskList({
    stateKey: STORAGE_KEY,
    perPageStorageKey: STORAGE_KEY_PER_PAGE,
    defaultPerPage: DEFAULT_PER_PAGE,
    filter: filters.filter,
  });

  useEffect(() => {
    const previousTitle = document.title;
    document.title = 'Recent Tasks — Argo Watcher';
    return () => {
      document.title = previousTitle;
    };
  }, []);

  return (
    <TaskListView
      list={list}
      filter={filters.filter}
      onClearFilters={filters.clearAll}
      header={<RecentTasksToolbar filters={filters} storageKey={STORAGE_KEY} />}
      emptyComponent={
        <EmptyState
          icon="inbox"
          title="No recent tasks so far…"
          description="Kick off a deployment and we’ll list it here automatically."
        />
      }
      footerStart={<ShortcutHint showScope={Boolean(identity?.email)} />}
    />
  );
};
