import { PillTabs, type PillTabSpec } from './PillTabs';

export type TaskScope = 'mine' | 'everyone';

interface ScopeTabsProps {
  readonly value: TaskScope;
  readonly onChange: (next: TaskScope) => void;
}

const TABS: readonly PillTabSpec[] = [
  { id: 'mine', label: 'Mine' },
  { id: 'everyone', label: 'Everyone' },
];

/**
 * @description Scopes the list to the signed-in user's own deployments. It
 * drives the backend's `author` filter, so it composes with the search box
 * rather than competing for it.
 */
export const ScopeTabs = ({ value, onChange }: ScopeTabsProps) => (
  <PillTabs
    tabs={TABS}
    value={value}
    onChange={next => onChange(next === 'mine' ? 'mine' : 'everyone')}
    ariaLabel="Deployment scope"
  />
);
