import { describe, expect, it } from 'vitest';
import { appStateColor } from './appStateColors';
import { deriveAppState } from './deriveOverview';
import { tokens } from '../../theme/tokens';
import type { AppSummary } from './types';

const summary = (over: Partial<AppSummary>): AppSummary => ({
  app: 'demo',
  project: 'acme',
  total: 10,
  deployed: 9,
  failed: 0,
  running: 0,
  last_status: 'deployed',
  last_created: 0,
  last_status_reason: '',
  median_duration_seconds: 0,
  recent_statuses: [],
  ...over,
});

describe('appStateColor', () => {
  it('paints a failing app in the failed palette', () => {
    expect(appStateColor('failing', false)).toBe(tokens.statusFailedFg);
    expect(appStateColor('failing', true)).toBe(tokens.statusFailedFgDark);
  });

  it('paints a deployed app in the deployed palette', () => {
    expect(appStateColor('deployed', false)).toBe(tokens.statusDeployedFg);
  });

  // The badge said "Failing" while wearing the success green, because its colour
  // came from last_status and its text from the derived state.
  it('never paints a failing app green, whatever its last status was', () => {
    const recovered = summary({
      failed: 3,
      last_status: 'deployed',
      recent_statuses: ['deployed', 'failed', 'failed', 'failed'],
    });

    expect(deriveAppState(recovered)).toBe('failing');
    for (const isDark of [false, true]) {
      const color = appStateColor(deriveAppState(recovered), isDark);
      expect(color).not.toBe(isDark ? tokens.statusDeployedFgDark : tokens.statusDeployedFg);
      expect(color).toBe(isDark ? tokens.statusFailedFgDark : tokens.statusFailedFg);
    }
  });

  it('gives every state a colour in both modes', () => {
    for (const state of ['failing', 'running', 'deployed', 'idle'] as const) {
      for (const isDark of [false, true]) {
        const color = appStateColor(state, isDark);
        expect(color).toBeTruthy();
      }
    }
  });
});
