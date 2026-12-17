import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { AppLayout } from './AppLayout';

vi.mock('./components/AppTopBar', () => ({ AppTopBar: () => <header>top bar</header> }));

describe('AppLayout', () => {
  it('shows the page in the main landmark, under the top bar', () => {
    render(<AppLayout>page</AppLayout>);

    expect(screen.getByRole('banner')).toBeInTheDocument();
    expect(screen.getByRole('main')).toHaveTextContent('page');
    expect(screen.getByRole('main')).not.toContainElement(screen.getByRole('banner'));
  });

  it('moves focus past the top bar on request', () => {
    render(<AppLayout>page</AppLayout>);

    fireEvent.click(screen.getByRole('button', { name: 'Skip to content' }));

    expect(screen.getByRole('main')).toContainElement(document.activeElement as HTMLElement);
  });
});
