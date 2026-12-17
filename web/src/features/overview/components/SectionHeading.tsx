import { Typography } from '@mui/material';

/** Title of one section of the overview. */
export const SectionHeading = ({ children }: { children: string }) => (
  <Typography component="h2" sx={{ fontSize: 16, fontWeight: 500 }}>
    {children}
  </Typography>
);
