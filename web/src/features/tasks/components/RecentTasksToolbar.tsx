import { useCallback, useMemo, useRef, useState } from 'react';
import { Stack } from '@mui/material';
import { useNavigate, useSearch } from '@tanstack/react-router';
import { useIdentity } from '../../../auth/useSession';
import type { TaskListQueryFilter } from '../../../data/tasks';
import { safeGetItem, safeRemoveItem, safeSetItem } from '../../../shared/utils';
import { useKeyboardShortcuts } from '../../../shared/hooks/useKeyboardShortcuts';
import { useRefreshTaskLists } from '../useTaskList';
import { ActiveFilterBar, type FilterChipDescriptor } from './ActiveFilterBar';
import { ListToolbar } from './ListToolbar';
import { RefreshControl } from './RefreshControl';
import { ScopeTabs, type TaskScope } from './ScopeTabs';
import { SearchInput } from './SearchInput';
import { StatusTabs } from './StatusTabs';

interface RecentFiltersValues {
  app: string;
  status: string | null;
  search: string;
  scope: TaskScope;
}

const DEFAULTS: RecentFiltersValues = { app: '', status: null, search: '', scope: 'everyone' };

const scopeChoicePath = (storageKey: string) => `${storageKey}.scopeChoice`;

/**
 * @description Reads the scope the reader last picked.
 * @param storageKey namespace this toolbar stores under
 * @returns the remembered scope, or the Everyone default when none is stored
 */
const readScopeChoice = (storageKey: string): TaskScope =>
  safeGetItem(scopeChoicePath(storageKey)) === 'mine' ? 'mine' : 'everyone';

/**
 * @description Records a scope the reader picked, or forgets it when they go
 * back to Everyone. Only a pick reaches here, which is what keeps a scope that
 * arrived from a shared link out of the reader's own default.
 * @param storageKey namespace this toolbar stores under
 * @param scope the scope just picked
 */
const writeScopeChoice = (storageKey: string, scope: TaskScope): void => {
  if (scope === 'mine') {
    safeSetItem(scopeChoicePath(storageKey), 'mine');
  } else {
    safeRemoveItem(scopeChoicePath(storageKey));
  }
};

export interface RecentTaskFilters {
  /** What the list is filtered by now. */
  readonly applied: RecentFiltersValues;
  /** `applied` as the task query takes it. */
  readonly filter: TaskListQueryFilter;
  /** Changes the named filters. Naming the scope makes it the remembered one. */
  readonly apply: (patch: Partial<RecentFiltersValues>) => void;
  /** Clears every filter and forgets the remembered scope. */
  readonly clearAll: () => void;
}

/**
 * @description Owns the Recent list's filters, so the page reads under them
 * and the toolbar edits them. They live in the URL alone: one that was
 * remembered would silently hide tasks on the next visit. The scope is the
 * exception. It defaults to "Everyone" — the readers of this list are on-call,
 * and their usual question is what the whole estate is doing — and a picked
 * scope is remembered. Until the identity lands, Mine filters nothing.
 * @param storageKey namespace the scope choice is stored under
 * @returns the filters, the filter to read under, and the functions changing them
 */
export const useRecentTaskFilters = (storageKey = 'recentTasks'): RecentTaskFilters => {
  const { identity } = useIdentity();
  const identityEmail = identity?.email ?? '';
  const urlSearch = useSearch({ from: '/tasks' });
  const navigate = useNavigate({ from: '/tasks' });
  const [scopeChoice, setScopeChoice] = useState(() => readScopeChoice(storageKey));

  const app = urlSearch.app ?? '';
  const status = urlSearch.status ?? null;
  const search = urlSearch.search ?? '';
  const scope = urlSearch.scope ?? scopeChoice;
  const applied = useMemo(() => ({ app, status, search, scope }), [app, status, search, scope]);
  const author = scope === 'mine' ? identityEmail : '';
  const filter = useMemo(
    () => ({
      ...(app && { app }),
      ...(status && { status }),
      ...(search && { search }),
      ...(author && { author }),
    }),
    [app, status, search, author],
  );

  const apply = useCallback(
    (patch: Partial<RecentFiltersValues>) => {
      const next = { ...applied, ...patch };
      // Only a pick is stored, so a scope that came from a link stays that visit's own.
      if (patch.scope) {
        setScopeChoice(patch.scope);
        writeScopeChoice(storageKey, patch.scope);
      }
      // Everyone stays in the URL only when a link put it there: it is what
      // overrides a remembered Mine for this visit.
      const everyone = patch.scope ? undefined : urlSearch.scope;
      void navigate({
        to: '.',
        search: previous => ({
          ...previous,
          app: next.app || undefined,
          status: next.status || undefined,
          search: next.search.trim() || undefined,
          scope: next.scope === 'mine' ? 'mine' : everyone,
        }),
        replace: true,
        resetScroll: false,
      });
    },
    [applied, navigate, storageKey, urlSearch.scope],
  );
  const clearAll = useCallback(() => apply(DEFAULTS), [apply]);

  return { applied, filter, apply, clearAll };
};

interface RecentTasksToolbarProps {
  readonly filters: RecentTaskFilters;
}

/**
 * @description Filter bar for the recent list: status and scope pills, search,
 * refresh and the active-filter chips. Anonymous mode has no identity to scope
 * by, so the scope control is hidden.
 */
export const RecentTasksToolbar = ({ filters }: RecentTasksToolbarProps) => {
  const handleRefresh = useRefreshTaskLists();
  const { identity } = useIdentity();
  const identityEmail = identity?.email ?? '';
  const scopeAvailable = Boolean(identityEmail);
  const searchFocusRef = useRef<(() => void) | null>(null);
  const { applied, apply, clearAll } = filters;

  const effectiveScope: TaskScope = scopeAvailable ? applied.scope : 'everyone';

  const handleStatusChange = useCallback(
    (next: string | null) => {
      apply({ status: next });
    },
    [apply],
  );

  const handleSearchChange = useCallback(
    (next: string) => {
      apply({ search: next });
    },
    [apply],
  );

  const handleScopeChange = useCallback((next: TaskScope) => apply({ scope: next }), [apply]);

  useKeyboardShortcuts(
    useMemo(
      () => ({
        '/': () => searchFocusRef.current?.(),
        a: () => handleStatusChange(null),
        i: () => handleStatusChange('in progress'),
        // `f` toggles rather than selects, since it is the tab an on-call
        // reader flips in and out of; `a` is how you get back from the others.
        f: () => handleStatusChange(applied.status === 'failed' ? null : 'failed'),
        ...(scopeAvailable
          ? { m: () => handleScopeChange(effectiveScope === 'mine' ? 'everyone' : 'mine') }
          : {}),
      }),
      [applied.status, effectiveScope, handleScopeChange, handleStatusChange, scopeAvailable],
    ),
  );

  const chips: FilterChipDescriptor[] = [];
  if (applied.app) {
    chips.push({
      key: 'app',
      labelPrefix: 'app',
      labelValue: applied.app,
      onRemove: () => apply({ app: '' }),
    });
  }
  if (applied.search) {
    chips.push({
      key: 'search',
      labelPrefix: 'search',
      labelValue: applied.search,
      onRemove: () => apply({ search: '' }),
    });
  }
  if (scopeAvailable && effectiveScope === 'mine') {
    chips.push({
      key: 'scope',
      labelPrefix: 'author',
      labelValue: identityEmail,
      onRemove: () => handleScopeChange('everyone'),
    });
  }

  return (
    <Stack spacing={0.5} sx={{ width: '100%' }}>
      <ListToolbar
        left={
          <>
            <StatusTabs value={applied.status} onChange={handleStatusChange} filter={filters.filter} />
            {scopeAvailable && (
              <ScopeTabs
                value={effectiveScope}
                onChange={handleScopeChange}
                identityEmail={identityEmail}
              />
            )}
          </>
        }
        right={
          <>
            <SearchInput
              value={applied.search}
              onChange={handleSearchChange}
              placeholder="Search app, author, image…"
              focusRef={searchFocusRef}
            />
            <RefreshControl onRefresh={handleRefresh} />
          </>
        }
      />
      <ActiveFilterBar chips={chips} onClearAll={chips.length > 0 ? clearAll : undefined} />
    </Stack>
  );
};
