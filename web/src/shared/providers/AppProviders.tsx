import type { ReactNode } from 'react';
import { ThemeModeProvider } from '../../theme/ThemeModeProvider';
import { DeployLockProvider } from '../../features/deployLock/DeployLockProvider';
import { DeployLockBanner } from '../../features/deployLock/DeployLockBanner';
import { ArgocdStatusProvider } from '../../features/argocdStatus/ArgocdStatusProvider';
import { ArgocdUnreachableBanner } from '../../features/argocdStatus/ArgocdUnreachableBanner';
import { TimezoneProvider } from './TimezoneProvider';
import { NotificationProvider } from './NotificationProvider';

interface AppProvidersProps {
  children: ReactNode;
}

export const AppProviders = ({ children }: AppProvidersProps) => (
  <ThemeModeProvider>
    <NotificationProvider>
      <TimezoneProvider>
        <ArgocdStatusProvider>
          <DeployLockProvider>
            {children}
            <DeployLockBanner />
            <ArgocdUnreachableBanner />
          </DeployLockProvider>
        </ArgocdStatusProvider>
      </TimezoneProvider>
    </NotificationProvider>
  </ThemeModeProvider>
);
