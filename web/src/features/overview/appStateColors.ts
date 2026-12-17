import { tokens } from '../../theme/tokens';
import type { AppState } from './deriveOverview';

const PALETTE: Readonly<Record<AppState, { light: string; dark: string }>> = {
  failing: { light: tokens.statusFailedFg, dark: tokens.statusFailedFgDark },
  running: { light: tokens.statusRunningFg, dark: tokens.statusRunningFgDark },
  deployed: { light: tokens.statusDeployedFg, dark: tokens.statusDeployedFgDark },
  idle: { light: tokens.statusInfoFg, dark: tokens.statusInfoFgDark },
};

/**
 * @description Colour for an app's lamp and state text on the overview, keyed by
 * the same derived state that supplies the text, so the two cannot disagree.
 * @param state the app's derived state
 * @param isDark whether the dark palette applies
 */
export const appStateColor = (state: AppState, isDark: boolean): string =>
  isDark ? PALETTE[state].dark : PALETTE[state].light;
