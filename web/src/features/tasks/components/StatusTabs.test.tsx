import { ThemeProvider } from '@mui/material/styles';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../../test/queryClientWrapper';
import type { TaskListQueryFilter } from '../../../data/tasks';
import { darkTheme } from '../../../theme';
import { tokens } from '../../../theme/tokens';
import { StatusTabs } from './StatusTabs';

const fetchTasks = vi.fn();
vi.mock('../../../data/tasks', () => ({
  fetchTasks: (...args: unknown[]) => fetchTasks(...args),
}));

const signOutIfAccessDenied = vi.fn();
vi.mock('../../../auth/useSignOut', () => ({
  useSignOutIfAccessDenied: () => signOutIfAccessDenied,
}));

const sampleData = [
  { id: '1', status: 'in progress' },
  { id: '2', status: 'in progress' },
  { id: '3', status: 'in progress' },
  { id: '4', status: 'failed' },
  { id: '5', status: 'failed' },
  { id: '6', status: 'failed' },
  { id: '7', status: 'failed' },
  { id: '8', status: 'failed' },
  { id: '9', status: 'failed' },
  { id: '10', status: 'failed' },
  { id: '11', status: 'deployed' },
];

const renderTabs = ({
  value = null,
  onChange = () => {},
  filter = { app: 'demo' },
}: {
  value?: string | null;
  onChange?: (next: string | null) => void;
  filter?: TaskListQueryFilter;
} = {}) => {
  const { wrapper } = createQueryClientWrapper();
  return render(<StatusTabs value={value} onChange={onChange} filter={filter} />, { wrapper });
};

describe('StatusTabs', () => {
  beforeEach(() => {
    fetchTasks.mockReset();
    fetchTasks.mockResolvedValue({ data: sampleData, total: sampleData.length });
    signOutIfAccessDenied.mockReset();
    signOutIfAccessDenied.mockResolvedValue(false);
  });

  // The count renders inside the tab button, so each tab's accessible name is
  // "<label> <count>" — asserting on the whole name pins a number to its pill.
  const expectTabCounts = async (all: string, inProgress: string, failed: string) => {
    expect(await screen.findByRole('tab', { name: `All ${all}` })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: `In progress ${inProgress}` })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: `Failed ${failed}` })).toBeInTheDocument();
  };

  it('renders three tabs with their counts', async () => {
    renderTabs();
    await expectTabCounts('11', '3', '7');
  });

  it('counts every status the UI marks as failed under Failed', async () => {
    const statuses = ['failed', 'aborted', 'argocd is unavailable', 'cancelled', 'app not found', 'deployed'];
    fetchTasks.mockResolvedValue({
      data: statuses.map((status, index) => ({ id: String(index), status })),
      total: statuses.length,
    });
    renderTabs();
    await expectTabCounts('6', '0', '3');
  });

  // Every pill comes from the status-agnostic count query, not the list.
  it('keeps every count independent of the selected status tab', async () => {
    renderTabs({ value: 'failed', filter: { app: 'demo', status: 'failed' } });

    await expectTabCounts('11', '3', '7');
  });

  it('marks the active tab as selected', () => {
    renderTabs({ value: 'failed' });
    expect(screen.getByRole('tab', { name: /Failed/ })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: /All/ })).toHaveAttribute('aria-selected', 'false');
  });

  it('emits null when "All" is clicked', () => {
    const onChange = vi.fn();
    renderTabs({ value: 'failed', onChange });
    fireEvent.click(screen.getByRole('tab', { name: /All/ }));
    expect(onChange).toHaveBeenCalledWith(null);
  });

  it('emits the chosen status when a status tab is clicked', () => {
    const onChange = vi.fn();
    renderTabs({ onChange });
    fireEvent.click(screen.getByRole('tab', { name: /In progress/ }));
    expect(onChange).toHaveBeenCalledWith('in progress');
  });

  it('issues a single wide query under the list filter minus status', async () => {
    renderTabs({ value: 'failed', filter: { app: 'demo', status: 'failed' } });

    await waitFor(() => expect(fetchTasks).toHaveBeenCalledTimes(1));
    expect(fetchTasks).toHaveBeenCalledWith({ filter: { app: 'demo' }, page: 1, perPage: 1000 });
  });

  it('shows a placeholder instead of zero when no snapshot has loaded yet', () => {
    fetchTasks.mockReturnValue(new Promise(() => {}));
    renderTabs();
    expect(screen.getAllByText('—')).toHaveLength(3);
    expect(screen.queryByText('0')).toBeNull();
  });

  it('keeps the placeholder when the count query fails', async () => {
    fetchTasks.mockRejectedValue(Object.assign(new Error('down'), { status: 500 }));
    renderTabs();

    await waitFor(() => expect(fetchTasks).toHaveBeenCalled());
    expect(screen.getAllByText('—')).toHaveLength(3);
  });

  it('sends a refused read through the sign-out check', async () => {
    const denied = Object.assign(new Error('expired'), { status: 401 });
    fetchTasks.mockRejectedValue(denied);
    renderTabs();

    await waitFor(() => expect(signOutIfAccessDenied).toHaveBeenCalledWith(denied));
  });

  it('appends "+" to status counts when the loaded page is truncated', async () => {
    fetchTasks.mockResolvedValue({ data: sampleData, total: 5000 });
    renderTabs();

    // Status pills surface the lower-bound suffix; the All pill is the query's
    // own total and stays exact.
    await expectTabCounts('5000', '3+', '7+');
    expect(screen.queryByText('5000+')).toBeNull();
  });

  it('does not suffix counts when data.length matches total', async () => {
    renderTabs();
    await expectTabCounts('11', '3', '7');
    expect(screen.queryByText('3+')).toBeNull();
  });

  it('renders a genuine zero once a snapshot with no matching tasks loads', async () => {
    fetchTasks.mockResolvedValue({ data: [], total: 0 });
    renderTabs();
    await waitFor(() => expect(screen.getAllByText('0')).toHaveLength(3));
    expect(screen.queryByText('—')).toBeNull();
  });

  it('raises the selected tab above a dark track', () => {
    const { wrapper } = createQueryClientWrapper();
    render(
      <ThemeProvider theme={darkTheme}>
        <StatusTabs value="failed" onChange={() => {}} filter={{ app: 'demo' }} />
      </ThemeProvider>,
      { wrapper },
    );
    expect(screen.getByRole('tablist')).toHaveStyle({ backgroundColor: tokens.canvasDark });
    expect(screen.getByRole('tab', { name: /Failed/ })).toHaveStyle({
      backgroundColor: tokens.surface2Dark,
    });
  });
});
