import HistoryIcon from '@mui/icons-material/History';
import { Box, Button, Typography } from '@mui/material';
import { useCanGoBack, useNavigate, useRouter } from '@tanstack/react-router';

interface PageMessageProps {
  readonly title: string;
  readonly description: string;
}

/** A whole-page message with a way back, shown in place of a page's content. */
const PageMessage = ({ title, description }: PageMessageProps) => {
  const router = useRouter();
  const navigate = useNavigate();
  const canGoBack = useCanGoBack();

  // With no in-app screen behind it, stepping back would leave the app.
  const handleBack = () => {
    if (canGoBack) {
      router.history.back();
    } else {
      void navigate({ to: '/tasks' });
    }
  };

  return (
    <Box role="alert" sx={{ textAlign: 'center', px: 2, py: 10 }}>
      <Typography component="h1" variant="h4" gutterBottom>
        {title}
      </Typography>
      <Typography color="text.secondary" sx={{ mb: 3 }}>
        {description}
      </Typography>
      <Button variant="contained" startIcon={<HistoryIcon />} onClick={handleBack}>
        Go back
      </Button>
    </Box>
  );
};

/** Shown for a URL no page answers to. */
export const NotFoundPage = () => (
  <PageMessage
    title="Not found"
    description="Either you typed a wrong URL, or you followed a bad link."
  />
);

/** Shown when a page throws while rendering; the top bar stays usable. */
export const PageErrorPage = () => (
  <PageMessage
    title="Something went wrong"
    description="This page could not be displayed. Go back, or reload to try again."
  />
);
