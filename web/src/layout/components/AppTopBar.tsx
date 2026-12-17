import ScheduleIcon from '@mui/icons-material/ScheduleOutlined';
import CalendarMonthIcon from '@mui/icons-material/CalendarMonthOutlined';
import DashboardIcon from '@mui/icons-material/DashboardOutlined';
import MenuBookIcon from '@mui/icons-material/MenuBookOutlined';
import GitHubIcon from '@mui/icons-material/GitHub';
import {
  AppBar,
  Box,
  IconButton,
  Link,
  Stack,
  Toolbar,
  Tooltip,
  Typography,
} from '@mui/material';
import { useNotify } from '../../shared/providers/NotificationProvider';
import { ButtonLink } from '../../shared/components/links';
import { useLocation } from '@tanstack/react-router';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { httpClient } from '../../data/httpClient';
import { ConfigDrawer } from './ConfigDrawer';
import logoUrl from '../../assets/logo.png';
import { useTimezone } from '../../shared/providers/TimezoneProvider';
import { tokens } from '../../theme/tokens';

const DOCS_BASE_URL = 'https://argo-watcher.readthedocs.io';
const GITHUB_REPO_URL = 'https://github.com/shini4i/argo-watcher';

const navigationButtons = [
  { to: '/tasks', icon: <ScheduleIcon fontSize="small" />, label: 'Recent' },
  { to: '/overview', icon: <DashboardIcon fontSize="small" />, label: 'Overview' },
  { to: '/history', icon: <CalendarMonthIcon fontSize="small" />, label: 'History' },
] as const;

const barLinkSx = {
  display: 'inline-flex',
  alignItems: 'center',
  gap: 1,
  height: 32,
  px: 1,
  borderRadius: `${tokens.radiusMd}px`,
  fontSize: 13,
  color: tokens.appBarTextSecondary,
  '&:hover': { color: tokens.appBarText, backgroundColor: tokens.appBarActive },
} as const;

export const AppTopBar = () => {
  const [version, setVersion] = useState<string>('—');
  const [drawerOpen, setDrawerOpen] = useState(false);
  const notify = useNotify();
  const pathname = useLocation({ select: location => location.pathname });
  const { timezone } = useTimezone();
  const browserZone = useMemo(() => Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'local', []);

  const fetchVersion = useCallback(async () => {
    try {
      const response = await httpClient<string>('/api/v1/version');
      if (typeof response.data === 'string' && response.data.trim()) {
        setVersion(response.data.trim());
      } else {
        setVersion('unknown');
      }
    } catch (error) {
      setVersion('unknown');
      const message = error instanceof Error ? error.message : 'Unable to fetch version';
      notify(message, { type: 'warning' });
    }
  }, [notify]);

  // The rule does not model the await boundary: `fetchVersion` writes state
  // only after the request settles.
  useEffect(() => {
    // oxlint-disable-next-line react/set-state-in-effect
    fetchVersion();
  }, [fetchVersion]);

  const docsUrl = useMemo(() => `${DOCS_BASE_URL}/en/v${version}`, [version]);
  const githubVersionUrl = useMemo(() => `${GITHUB_REPO_URL}/tree/v${version}`, [version]);

  return (
    <>
      <AppBar
        color="primary"
        enableColorOnDark
        position="sticky"
        elevation={0}
        sx={theme => ({
          backgroundColor: theme.palette.mode === 'dark' ? tokens.appBarDark : tokens.appBar,
          color: tokens.appBarText,
          borderRadius: 0,
          borderBottom: `1px solid ${theme.palette.divider}`,
        })}
      >
        <Toolbar sx={{ minHeight: { xs: 56, sm: 56 }, px: { xs: 1, sm: 1, lg: 3 } }}>
          <Stack
            direction="row"
            spacing={1}
            sx={{
              alignItems: 'center',
              width: '100%',
              flexWrap: { xs: 'wrap', md: 'nowrap' },
              rowGap: { xs: 0.75, md: 0 }
            }}>
            <IconButton
              size="small"
              color="inherit"
              edge="start"
              onClick={() => setDrawerOpen(true)}
              aria-label="Open configuration drawer"
              disableRipple
              sx={{ p: 0.5, cursor: 'pointer' }}
            >
              <Box
                component="img"
                src={logoUrl}
                alt="Argo Watcher Logo"
                sx={{ width: 35, height: 'auto' }}
              />
            </IconButton>
            <Typography
              component="div"
              sx={{
                display: { xs: 'none', sm: 'block' },
                fontSize: 15,
                fontWeight: 500,
              }}
            >
              Argo Watcher
            </Typography>

            <Stack
              direction="row"
              spacing={0.5}
              sx={{
                alignItems: 'center',
                ml: { xs: 0, md: 2 },
                flexGrow: 1,
                justifyContent: { xs: 'center', md: 'flex-start' }
              }}>
              {navigationButtons.map(button => {
                const active = pathname === button.to;
                return (
                  <ButtonLink
                    key={button.to}
                    to={button.to}
                    color="inherit"
                    aria-label={button.label}
                    aria-current={active ? 'page' : undefined}
                    sx={{
                      ...barLinkSx,
                      minWidth: 0,
                      px: 1.5,
                      fontWeight: 500,
                      ...(active && {
                        color: tokens.appBarText,
                        backgroundColor: tokens.appBarActive,
                      }),
                    }}
                  >
                    {button.icon}
                    <Box component="span" sx={{ display: { xs: 'none', sm: 'inline' } }}>
                      {button.label}
                    </Box>
                  </ButtonLink>
                );
              })}
            </Stack>

            <Stack
              direction="row"
              spacing={0.5}
              sx={{
                alignItems: 'center',
                flexWrap: 'wrap',
                rowGap: 0.5
              }}>
              <Tooltip
                describeChild
                title={timezone === 'utc' ? 'Times are in UTC' : 'Times are in your local timezone'}
              >
                <Typography
                  component="span"
                  sx={{ fontSize: 13, px: 1, color: tokens.appBarTextSecondary }}
                >
                  {timezone === 'utc' ? 'UTC' : `Local (${browserZone})`}
                </Typography>
              </Tooltip>
              <Tooltip title="Documentation">
                <Link
                  href={docsUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  underline="none"
                  aria-label={`Open documentation for version ${version}`}
                  sx={barLinkSx}
                >
                  <MenuBookIcon fontSize="small" />
                </Link>
              </Tooltip>
              <Tooltip title="GitHub repository">
                <Link
                  href={githubVersionUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  underline="none"
                  aria-label={`Open GitHub tag ${version}`}
                  sx={barLinkSx}
                >
                  <GitHubIcon fontSize="small" />
                  <Box component="span" sx={{ fontFamily: tokens.fontMono, fontSize: 12 }}>
                    {version}
                  </Box>
                </Link>
              </Tooltip>
            </Stack>
          </Stack>
        </Toolbar>
      </AppBar>
      <ConfigDrawer open={drawerOpen} onClose={() => setDrawerOpen(false)} version={version} />
    </>
  );
};
