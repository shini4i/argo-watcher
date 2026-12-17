import type { PaletteMode, ThemeOptions } from '@mui/material';
import { createTheme } from '@mui/material/styles';
import { tokens } from './tokens';

const getDesignTokens = (mode: PaletteMode): ThemeOptions => {
  const isDark = mode === 'dark';
  const accent = isDark ? tokens.accentDark : tokens.accent;
  const textPrimary = isDark ? tokens.textPrimaryDark : tokens.textPrimary;
  const surface = isDark ? tokens.surfaceDark : tokens.surface;
  const canvas = isDark ? tokens.canvasDark : tokens.canvas;

  return {
    palette: {
      mode,
      // Primary actions are ink on paper; the accent is kept for links and selection.
      primary: { main: textPrimary, contrastText: isDark ? tokens.canvasDark : tokens.surface },
      secondary: { main: accent },
      info: { main: accent },
      success: { main: isDark ? tokens.statusDeployedFgDark : tokens.statusDeployedFg },
      warning: { main: isDark ? tokens.statusRunningFgDark : tokens.statusRunningFg },
      error: { main: isDark ? tokens.statusFailedFgDark : tokens.statusFailedFg },
      background: { default: canvas, paper: surface },
      text: {
        primary: textPrimary,
        secondary: isDark ? tokens.textSecondaryDark : tokens.textSecondary,
        disabled: isDark ? tokens.textDisabledDark : tokens.textDisabled,
      },
      divider: isDark ? tokens.dividerDark : tokens.divider,
    },
    shape: { borderRadius: tokens.radiusMd },
    typography: {
      fontFamily: tokens.fontSans,
      fontWeightMedium: 500,
      fontWeightBold: 600,
      h6: { fontSize: 18, fontWeight: 500 },
      button: { textTransform: 'none', fontWeight: 500 },
    },
    components: {
      MuiCssBaseline: {
        styleOverrides: {
          body: { backgroundColor: canvas },
          '#root': {
            minHeight: '100%',
            backgroundColor: 'inherit',
          },
          // MUI removes the browser's outline from its buttons.
          'a:focus-visible, button:focus-visible': {
            outline: `2px solid ${accent}`,
            outlineOffset: 2,
          },
        },
      },
      MuiPaper: {
        styleOverrides: {
          // Drops MUI's dark-mode elevation overlay, which lightens the surface.
          root: { backgroundImage: 'none' },
        },
      },
      MuiButtonBase: {
        // Buttons do not inherit the page font on their own.
        styleOverrides: { root: { fontFamily: 'inherit' } },
      },
      MuiButton: {
        defaultProps: { disableElevation: true },
        styleOverrides: {
          outlined: { borderColor: isDark ? tokens.dividerStrongDark : tokens.dividerStrong },
        },
      },
      MuiDialog: {
        styleOverrides: {
          paper: ({ theme }) => ({
            border: `1px solid ${theme.palette.divider}`,
            borderRadius: tokens.radiusLg,
          }),
        },
      },
      MuiDialogActions: {
        styleOverrides: {
          root: {
            padding: '8px 24px 20px',
          },
        },
      },
      MuiTableCell: {
        styleOverrides: {
          root: {
            padding: '12px',
          },
          head: ({ theme }) => ({
            fontSize: 12,
            fontWeight: 500,
            color: theme.palette.text.secondary,
          }),
        },
      },
    },
  };
};

export const createAppTheme = (mode: PaletteMode) => createTheme(getDesignTokens(mode));

export const lightTheme = createAppTheme('light');
export const darkTheme = createAppTheme('dark');

export { ThemeModeProvider, useThemeMode } from './ThemeModeProvider';
export { tokens } from './tokens';
