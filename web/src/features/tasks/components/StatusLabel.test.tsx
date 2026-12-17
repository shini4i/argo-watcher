import { ThemeProvider } from '@mui/material/styles';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { darkTheme } from '../../../theme';
import { tokens } from '../../../theme/tokens';
import { StatusLabel } from './StatusLabel';

describe('StatusLabel', () => {
  it('renders the deployed status with its display label', () => {
    render(<StatusLabel status="deployed" />);
    expect(screen.getByRole('status')).toHaveAttribute('aria-label', 'Deployed');
    expect(screen.getByText('Deployed')).toBeInTheDocument();
  });

  it('shortens the in-progress label to "Running"', () => {
    render(<StatusLabel status="in progress" />);
    expect(screen.getByText('Running')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveAttribute('aria-label', 'In Progress');
  });

  it('renders failed status with its label', () => {
    render(<StatusLabel status="failed" />);
    expect(screen.getByText('Failed')).toBeInTheDocument();
  });

  it('shortens the app-not-found label to "Not found"', () => {
    render(<StatusLabel status="app not found" />);
    expect(screen.getByText('Not found')).toBeInTheDocument();
  });

  it('falls back to "Unknown" when no status is provided', () => {
    render(<StatusLabel status={null} />);
    expect(screen.getByText('Unknown')).toBeInTheDocument();
  });

  it('colours the text of every failed status, and of no other', () => {
    const { rerender } = render(<StatusLabel status="aborted" />);
    expect(screen.getByText('Aborted')).toHaveStyle({ color: tokens.statusFailedFg });

    rerender(<StatusLabel status="failed" />);
    expect(screen.getByText('Failed')).toHaveStyle({ color: tokens.statusFailedFg });

    rerender(<StatusLabel status="deployed" />);
    expect(screen.getByText('Deployed')).not.toHaveStyle({ color: tokens.statusDeployedFg });
    expect(screen.getByTestId('status-lamp')).toHaveStyle({
      backgroundColor: tokens.statusDeployedFg,
    });
  });

  it('passes unknown statuses through verbatim', () => {
    render(<StatusLabel status="custom" />);
    expect(screen.getByText('custom')).toBeInTheDocument();
  });

  it('uses the dark palette in dark mode', () => {
    render(
      <ThemeProvider theme={darkTheme}>
        <StatusLabel status="failed" />
      </ThemeProvider>,
    );
    expect(screen.getByText('Failed')).toHaveStyle({ color: tokens.statusFailedFgDark });
  });
});
