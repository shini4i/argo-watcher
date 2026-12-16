import { Route } from 'react-router-dom';
import { Admin, CustomRoutes, Resource } from 'react-admin';
import { AppLayout } from './layout/AppLayout';
import { dataProvider } from './data/dataProvider';
import { queryClient } from './data/queryClient';
import { authProvider } from './auth/authProvider';
import { RecentTasksList } from './features/tasks/RecentTasksList';
import { HistoryTasksList } from './features/tasks/HistoryTasksList';
import { OverviewPage } from './features/overview/OverviewPage';
import { RaNotificationBridge } from './layout/components/RaNotificationBridge';
import { CheckAuthOnNavigation } from './auth/useCheckAuthOnNavigation';
import { TaskShow } from './features/tasks/show/TaskShow';
import { AppTokensPage } from './features/appTokens/AppTokensPage';
import { useThemeMode } from './theme';

/**
 * `loginPage={false}` disables React-admin's built-in username/password login form.
 * This app authenticates exclusively via a top-level OIDC redirect (see
 * authProvider), so the stock form is never a valid entry point; leaving it enabled
 * only surfaced it as a misleading fallback when the provider was misconfigured.
 */
export const App = () => {
  const { theme } = useThemeMode();

  return (
    <>
      <CheckAuthOnNavigation />
      <Admin
        layout={AppLayout}
        dataProvider={dataProvider}
        queryClient={queryClient}
        authProvider={authProvider}
        notification={RaNotificationBridge}
        loginPage={false}
        disableTelemetry
        theme={theme}
      >
        <Resource name="tasks" options={{ label: 'Recent Tasks' }} list={RecentTasksList} />
        <CustomRoutes>
          <Route path="/overview" element={<OverviewPage />} />
          <Route path="/history" element={<HistoryTasksList />} />
          <Route path="/task/:id" element={<TaskShow />} />
          <Route path="/app-tokens" element={<AppTokensPage />} />
        </CustomRoutes>
      </Admin>
    </>
  );
};
