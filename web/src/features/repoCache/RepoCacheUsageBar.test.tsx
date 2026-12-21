import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { RepoCacheUsageBar, formatBytes } from './RepoCacheUsageBar';
import { getRepoCacheUsage, type RepoCacheUsage } from './repoCacheService';

vi.mock('./repoCacheService', () => ({
  getRepoCacheUsage: vi.fn(),
}));

const GiB = 1024 ** 3;

/** Settles a usage read the test holds open. */
interface Settle {
  resolve: (usage: RepoCacheUsage) => void;
  reject: (error: Error) => void;
}

describe('formatBytes', () => {
  it.each([
    [0, '0 B'],
    [512, '512 B'],
    [1536, '1.5 KiB'],
    [200 * 1024 ** 2, '200 MiB'],
    [9.84 * GiB, '9.8 GiB'],
  ])('formats %d as %s', (bytes, expected) => {
    expect(formatBytes(bytes)).toBe(expected);
  });
});

describe('RepoCacheUsageBar', () => {
  beforeEach(() => {
    vi.mocked(getRepoCacheUsage).mockReset();
  });

  it('shows the share of the writable space the volume uses', async () => {
    // 1 GiB stays reserved for root: the bar measures against used + available, like df.
    vi.mocked(getRepoCacheUsage).mockResolvedValue({
      total_bytes: 10 * GiB,
      used_bytes: 3 * GiB,
      available_bytes: 6 * GiB,
      repos: 2,
    });

    render(<RepoCacheUsageBar refreshKey={0} />);

    const bar = await screen.findByRole('progressbar', { name: 'Repository cache volume usage' });
    expect(bar).toHaveAttribute('aria-valuenow', '33');
    expect(screen.getByText('3.0 GiB used of 10 GiB')).toBeInTheDocument();
    expect(screen.getByText('6.0 GiB free · 2 cached repositories on this replica')).toBeInTheDocument();
  });

  it('uses the singular for one cached repository', async () => {
    vi.mocked(getRepoCacheUsage).mockResolvedValue({
      total_bytes: GiB,
      used_bytes: 0,
      available_bytes: GiB,
      repos: 1,
    });

    render(<RepoCacheUsageBar refreshKey={0} />);

    expect(await screen.findByText('1.0 GiB free · 1 cached repository on this replica')).toBeInTheDocument();
  });

  it.each([
    [74, 'MuiLinearProgress-colorPrimary'],
    [75, 'MuiLinearProgress-colorWarning'],
    [89, 'MuiLinearProgress-colorWarning'],
    [90, 'MuiLinearProgress-colorError'],
  ])('colours the bar for %d%% use', async (percent, colorClass) => {
    vi.mocked(getRepoCacheUsage).mockResolvedValue({
      total_bytes: 100 * GiB,
      used_bytes: percent * GiB,
      available_bytes: (100 - percent) * GiB,
      repos: 1,
    });

    render(<RepoCacheUsageBar refreshKey={0} />);

    const bar = await screen.findByRole('progressbar', { name: 'Repository cache volume usage' });
    expect(bar).toHaveClass(colorClass);
  });

  it('shows 0% for a volume that reports no space', async () => {
    vi.mocked(getRepoCacheUsage).mockResolvedValue({ total_bytes: 0, used_bytes: 0, available_bytes: 0, repos: 0 });

    render(<RepoCacheUsageBar refreshKey={0} />);

    const bar = await screen.findByRole('progressbar', { name: 'Repository cache volume usage' });
    expect(bar).toHaveAttribute('aria-valuenow', '0');
    expect(screen.getByText('0%')).toBeInTheDocument();
  });

  it('says the usage is unavailable when the request fails', async () => {
    vi.mocked(getRepoCacheUsage).mockRejectedValue(new Error('internal error'));

    render(<RepoCacheUsageBar refreshKey={0} />);

    expect(await screen.findByText('Volume usage is unavailable.')).toBeInTheDocument();
    expect(screen.queryByRole('progressbar', { name: 'Repository cache volume usage' })).toBeNull();
  });

  it.each([
    ['answers', (settle: Settle) => settle.resolve({ total_bytes: GiB, used_bytes: 0, available_bytes: GiB, repos: 9 })],
    ['fails', (settle: Settle) => settle.reject(new Error('internal error'))],
  ])('ignores an earlier read that %s after a newer one', async (_name, finishEarlier) => {
    let earlier: Settle = { resolve: () => undefined, reject: () => undefined };
    vi.mocked(getRepoCacheUsage)
      .mockReturnValueOnce(new Promise((resolve, reject) => { earlier = { resolve, reject }; }))
      .mockResolvedValueOnce({ total_bytes: GiB, used_bytes: 0, available_bytes: GiB, repos: 2 });

    const { rerender } = render(<RepoCacheUsageBar refreshKey={0} />);
    rerender(<RepoCacheUsageBar refreshKey={1} />);
    await screen.findByText(/2 cached repositories/);

    finishEarlier(earlier);
    await new Promise(resolve => setTimeout(resolve, 0));

    expect(screen.getByText(/2 cached repositories/)).toBeInTheDocument();
    expect(screen.queryByText('Volume usage is unavailable.')).toBeNull();
  });

  it('reads the usage again when the refresh key changes', async () => {
    vi.mocked(getRepoCacheUsage).mockResolvedValue({
      total_bytes: GiB,
      used_bytes: 0,
      available_bytes: GiB,
      repos: 0,
    });

    const { rerender } = render(<RepoCacheUsageBar refreshKey={0} />);
    await screen.findByRole('progressbar', { name: 'Repository cache volume usage' });
    rerender(<RepoCacheUsageBar refreshKey={1} />);

    await vi.waitFor(() => expect(getRepoCacheUsage).toHaveBeenCalledTimes(2));
  });
});
