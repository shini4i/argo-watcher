import { tokens } from '../../../theme/tokens';

/** `neutral` covers a reason that reports an outcome rather than a failure. */
export type FailureTone = 'error' | 'neutral';

/**
 * @description Colour of the lamp and label on a status-reason panel. The panel
 * itself stays neutral, so the status is the only colour on it.
 * @param tone whether the reason reports a failure or an outcome
 * @param isDark whether the active palette mode is dark
 */
export const failureToneColor = (tone: FailureTone, isDark: boolean): string => {
  if (tone === 'error') {
    return isDark ? tokens.statusFailedFgDark : tokens.statusFailedFg;
  }
  return isDark ? tokens.statusInfoFgDark : tokens.statusInfoFg;
};
