import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ScopeTabs } from './ScopeTabs';

describe('ScopeTabs', () => {
  it('marks the active scope for assistive technology', () => {
    render(<ScopeTabs value="mine" onChange={vi.fn()} />);

    expect(screen.getByRole('tab', { name: /Mine/ })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'false');
  });

  it('names the group so the two pill rows are distinguishable', () => {
    render(<ScopeTabs value="mine" onChange={vi.fn()} />);
    expect(screen.getByRole('tablist', { name: 'Deployment scope' })).toBeInTheDocument();
  });

  it('reports the chosen scope', () => {
    const onChange = vi.fn();
    render(<ScopeTabs value="mine" onChange={onChange} />);

    fireEvent.click(screen.getByRole('tab', { name: /Everyone/ }));
    expect(onChange).toHaveBeenCalledWith('everyone');

    fireEvent.click(screen.getByRole('tab', { name: /Mine/ }));
    expect(onChange).toHaveBeenCalledWith('mine');
  });
});
