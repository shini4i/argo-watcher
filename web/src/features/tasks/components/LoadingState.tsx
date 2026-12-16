import { Box, CircularProgress } from '@mui/material';

/**
 * Standalone spinner placeholder for pages without a table of their own;
 * the task lists show placeholder rows instead.
 */
export const LoadingState = () => (
  <Box
    role="status"
    aria-label="Loading"
    sx={{
      minHeight: 320,
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'center',
    }}
  >
    <CircularProgress size={32} thickness={4} />
  </Box>
);
