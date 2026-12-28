import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { RepoCacheUsageBar, formatBytes } from './RepoCacheUsageBar';

const GiB = 1024 ** 3;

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
  it('shows the share of the writable space the volume uses', () => {
    // 1 GiB stays reserved for root: the bar measures against used + available, like df.
    const usage = { total_bytes: 10 * GiB, used_bytes: 3 * GiB, available_bytes: 6 * GiB, repos: 2 };
    render(<RepoCacheUsageBar usage={usage} label="Usage" />);

    expect(screen.getByRole('progressbar', { name: 'Usage' })).toHaveAttribute('aria-valuenow', '33');
    expect(screen.getByText('3.0 GiB used of 10 GiB')).toBeInTheDocument();
    expect(screen.getByText('6.0 GiB free · 2 cached repositories')).toBeInTheDocument();
  });

  it('uses the singular for one cached repository', () => {
    const usage = { total_bytes: GiB, used_bytes: 0, available_bytes: GiB, repos: 1 };
    render(<RepoCacheUsageBar usage={usage} label="Usage" />);

    expect(screen.getByText('1.0 GiB free · 1 cached repository')).toBeInTheDocument();
  });

  it.each([
    [74, 'MuiLinearProgress-colorPrimary'],
    [75, 'MuiLinearProgress-colorWarning'],
    [89, 'MuiLinearProgress-colorWarning'],
    [90, 'MuiLinearProgress-colorError'],
  ])('colours the bar for %d%% use', (percent, colorClass) => {
    const usage = {
      total_bytes: 100 * GiB,
      used_bytes: percent * GiB,
      available_bytes: (100 - percent) * GiB,
      repos: 1,
    };
    render(<RepoCacheUsageBar usage={usage} label="Usage" />);

    expect(screen.getByRole('progressbar', { name: 'Usage' })).toHaveClass(colorClass);
  });

  it('shows 0% for a volume that reports no space', () => {
    const usage = { total_bytes: 0, used_bytes: 0, available_bytes: 0, repos: 0 };
    render(<RepoCacheUsageBar usage={usage} label="Usage" />);

    expect(screen.getByRole('progressbar', { name: 'Usage' })).toHaveAttribute('aria-valuenow', '0');
    expect(screen.getByText('0%')).toBeInTheDocument();
  });

  it('says so when the replica could not read its volume', () => {
    render(<RepoCacheUsageBar usage={null} label="Usage" />);

    expect(screen.getByText('Volume usage is unavailable.')).toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).toBeNull();
  });
});
