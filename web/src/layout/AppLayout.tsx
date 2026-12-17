import type { ReactNode } from 'react';
import { Box, Button } from '@mui/material';
import { AppTopBar } from './components/AppTopBar';

const CONTENT_ID = 'main-content';

/** Off-screen until focused, so a keyboard user can jump over the top bar. */
const SkipToContent = () => (
  <Button
    variant="contained"
    onClick={() => document.getElementById(CONTENT_ID)?.focus()}
    sx={theme => ({
      position: 'fixed',
      left: theme.spacing(2),
      top: theme.spacing(-10),
      zIndex: theme.zIndex.tooltip,
      '&:focus': { top: theme.spacing(2) },
    })}
  >
    Skip to content
  </Button>
);

/** The frame around every page: the top bar, then the page filling the rest of the window. */
export const AppLayout = ({ children }: { readonly children: ReactNode }) => (
  <Box
    sx={{
      display: 'flex',
      flexDirection: 'column',
      position: 'relative',
      zIndex: 1,
      minHeight: '100vh',
      // Grows with a table wider than the window, so the top bar spans it too.
      minWidth: 'fit-content',
      width: '100%',
      backgroundColor: 'background.default',
    }}
  >
    <SkipToContent />
    <AppTopBar />
    <Box component="main" sx={{ display: 'flex', flexGrow: 1 }}>
      <Box
        id={CONTENT_ID}
        tabIndex={-1}
        sx={{
          display: 'flex',
          flexDirection: 'column',
          flexGrow: 1,
          flexBasis: 0,
          zIndex: 2,
          px: { xs: 1, lg: 3 },
          outline: 'none',
        }}
      >
        {children}
      </Box>
    </Box>
  </Box>
);
