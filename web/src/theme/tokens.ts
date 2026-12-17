/**
 * Centralised design tokens shared across the MUI palette, component overrides,
 * and one-off component primitives. New colours/spacing should land here first
 * and only then be referenced from `theme/index.ts` or component code.
 */
export const tokens = {
  // the single accent: links, selection and keyboard focus
  accent: '#1F5FBF',
  accentDark: '#7FB0F5',
  accentSoft: 'rgba(31, 95, 191, 0.10)',
  accentSoftDark: 'rgba(127, 176, 245, 0.16)',

  // Status colours, the only other hues in the interface. Each clears 4.5:1 as
  // text on every surface of its mode; do not lighten (light) or darken (dark).
  statusDeployedFg: '#197A40',
  statusDeployedFgDark: '#4CC38A',
  statusFailedFg: '#C62F2F',
  statusFailedFgDark: '#F47A78',
  statusRunningFg: '#A65A00',
  statusRunningFgDark: '#E9A83E',
  statusInfoFg: '#67676C',
  statusInfoFgDark: '#96969C',

  // a lamp with nothing to report, and an empty slot in the outcome strip
  lampUnlit: 'rgba(23, 23, 23, 0.14)',
  lampUnlitDark: 'rgba(237, 237, 237, 0.16)',

  // The app bar is dark in both modes, because the logo is white artwork.
  appBar: '#1B1B1D',
  appBarDark: '#0F0F10',
  appBarText: '#EDEDED',
  appBarTextSecondary: '#A1A1A6',
  appBarActive: 'rgba(237, 237, 237, 0.12)',

  canvas: '#FAFAFA',
  surface: '#FFFFFF',
  surface2: '#F4F4F5',

  canvasDark: '#141415',
  surfaceDark: '#19191B',
  surface2Dark: '#232325',

  divider: 'rgba(23, 23, 23, 0.10)',
  dividerStrong: 'rgba(23, 23, 23, 0.22)',
  dividerDark: 'rgba(237, 237, 237, 0.10)',
  dividerStrongDark: 'rgba(237, 237, 237, 0.22)',

  textPrimary: '#171717',
  textSecondary: '#525252',
  textDisabled: '#737373',
  textPrimaryDark: '#EDEDED',
  textSecondaryDark: '#A1A1A6',
  textDisabledDark: '#85858B',

  fontSans: '"IBM Plex Sans",system-ui,-apple-system,"Segoe UI",sans-serif',
  fontMono: '"JetBrains Mono",ui-monospace,SFMono-Regular,Menlo,monospace',

  /** Widest a page of cards grows, in px, so a row stays readable from end to end. */
  pageMaxWidth: 1600,

  radiusSm: 6,
  radiusMd: 8,
  radiusLg: 12,

  rowHoverLight: '#F7F7F8',
  rowHoverDark: '#1F1F21',
} as const;

export type DesignTokens = typeof tokens;
