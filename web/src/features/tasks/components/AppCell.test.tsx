import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { AppCell, describeProject } from './AppCell';

describe('describeProject', () => {
  it('treats non-URL strings as plain labels', () => {
    expect(describeProject('infra/prod')).toEqual({ isUrl: false, label: 'infra/prod' });
  });

  it('extracts host + last path segment from URLs', () => {
    expect(describeProject('https://github.com/org/repo/')).toEqual({
      isUrl: true,
      label: 'github.com/repo',
      href: 'https://github.com/org/repo/',
    });
  });

  it('returns just the host when no path is present', () => {
    expect(describeProject('https://example.com/')).toEqual({
      isUrl: true,
      label: 'example.com',
      href: 'https://example.com/',
    });
  });
});

describe('AppCell', () => {
  it('renders the app name', () => {
    render(<AppCell app="checkout-api" />);
    expect(screen.getByText('checkout-api')).toBeInTheDocument();
  });

  it('flags a rollback beneath the app name, where it qualifies the deployment', () => {
    render(<AppCell app="checkout-api" isRollback />);
    expect(screen.getByText('Rollback')).toBeInTheDocument();
  });

  it('shows no badge for an ordinary deployment', () => {
    render(<AppCell app="checkout-api" />);
    expect(screen.queryByText('Rollback')).toBeNull();
  });
});
