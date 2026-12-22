import { useEffect } from 'react';
import { HistoryFilters, useHistoryTaskFilters } from './components/HistoryFilters';
import { TaskListView } from './components/TaskListView';
import { EmptyState } from './components/EmptyState';
import { useTaskList } from './useTaskList';

const STORAGE_KEY_PER_PAGE = 'historyTasks.perPage';
const DEFAULT_PER_PAGE = 25;

/** Routed at `/history`. */
export const HistoryTasksList = () => {
  const filters = useHistoryTaskFilters();
  const list = useTaskList({
    stateKey: 'historyTasks',
    perPageStorageKey: STORAGE_KEY_PER_PAGE,
    defaultPerPage: DEFAULT_PER_PAGE,
    filter: filters.filter,
  });

  useEffect(() => {
    const previousTitle = document.title;
    document.title = 'History Tasks — Argo Watcher';
    return () => {
      document.title = previousTitle;
    };
  }, []);

  return (
    <TaskListView
      list={list}
      filter={filters.filter}
      onClearFilters={filters.clearAll}
      header={<HistoryFilters filters={filters} records={list.data} />}
      emptyComponent={
        <EmptyState
          icon="filter"
          title="No deployments in the last 24 hours"
          description="Pick a longer date range to see older ones."
        />
      }
    />
  );
};
