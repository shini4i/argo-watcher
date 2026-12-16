import type { PaletteMode, ThemeOptions } from '@mui/material';
import { createTheme } from '@mui/material/styles';
import { tokens } from './tokens';

const getDesignTokens = (mode: PaletteMode): ThemeOptions => ({
  palette: {
    mode,
    primary: {
      main: mode === 'light' ? tokens.ink : tokens.accent,
    },
    secondary: {
      main: '#ff9800',
    },
    ...(mode === 'dark'
      ? {
          background: {
            default: tokens.canvasDark,
            paper: tokens.surfaceDark,
          },
          text: {
            primary: tokens.textPrimaryDark,
            secondary: tokens.textSecondaryDark,
            disabled: tokens.textDisabledDark,
          },
          divider: tokens.dividerDark,
        }
      : {
          background: {
            default: tokens.surface,
            paper: tokens.surface,
          },
          text: {
            primary: tokens.textPrimary,
            secondary: tokens.textSecondary,
            disabled: tokens.textDisabled,
          },
          divider: tokens.divider,
        }),
  },
  typography: {
    fontFamily: tokens.fontSans,
  },
  components: {
    MuiCssBaseline: {
      styleOverrides: {
        body: {
          backgroundColor: mode === 'light' ? tokens.surface : tokens.canvasDark,
          transition: 'background-color 0.3s ease, color 0.3s ease',
        },
        '#root': {
          minHeight: '100%',
          backgroundColor: 'inherit',
        },
      },
    },
    MuiPaper: {
      styleOverrides: {
        root: {
          transition: 'background-color 0.3s ease, color 0.3s ease, border-color 0.3s ease',
        },
      },
    },
    MuiDialog: {
      styleOverrides: {
        paper: ({ theme }) => ({
          // Drops MUI's dark-mode elevation overlay, which turns the surface grey.
          backgroundImage: 'none',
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
    MuiDrawer: {
      styleOverrides: {
        paper: {
          backgroundImage: 'none',
        },
      },
    },
    MuiTableCell: {
      styleOverrides: {
        root: {
          padding: '12px',
        },
      },
    },
    MuiAppBar: {
      styleOverrides: {
        colorPrimary:
          mode === 'dark'
            ? {
                backgroundImage: tokens.appBarGradientDark,
              }
            : {
                backgroundImage: 'none',
              },
      },
    },
  },
});

export const createAppTheme = (mode: PaletteMode) => createTheme(getDesignTokens(mode));

export const lightTheme = createAppTheme('light');
export const darkTheme = createAppTheme('dark');

export { ThemeModeProvider, useThemeMode } from './ThemeModeProvider';
export { tokens } from './tokens';
