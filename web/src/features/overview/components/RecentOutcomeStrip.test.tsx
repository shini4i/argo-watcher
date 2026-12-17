import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { tokens } from '../../../theme/tokens';
import { RECENT_OUTCOME_SLOTS } from '../deriveOverview';
import { RecentOutcomeStrip } from './RecentOutcomeStrip';

describe('RecentOutcomeStrip', () => {
  it('reads oldest to newest, though the statuses arrive newest first', () => {
    render(<RecentOutcomeStrip statuses={['failed', 'deployed', 'in progress']} height={12} />);

    const strip = screen.getByRole('img', {
      name: 'Last 3 outcomes, oldest first: Running, Deployed, Failed',
    });
    expect(strip.lastElementChild).toHaveStyle({ backgroundColor: tokens.statusFailedFg });
  });

  it('keeps the slots of a young application drawn, unlit and first', () => {
    render(<RecentOutcomeStrip statuses={['deployed']} height={12} />);

    const slots = [...screen.getByRole('img').children];
    expect(slots).toHaveLength(RECENT_OUTCOME_SLOTS);
    for (const slot of slots.slice(0, -1)) {
      expect(slot).toHaveStyle({ backgroundColor: tokens.lampUnlit });
    }
  });

  it('drops the oldest outcomes beyond its slots', () => {
    const statuses = [...Array<string>(RECENT_OUTCOME_SLOTS).fill('deployed'), 'failed'];
    render(<RecentOutcomeStrip statuses={statuses} height={12} />);

    const strip = screen.getByRole('img');
    expect(strip.children).toHaveLength(RECENT_OUTCOME_SLOTS);
    expect(strip).not.toHaveAccessibleName(/Failed/);
  });
});
