import React from 'react';
import ReactDOM from 'react-dom/client';
import '@fontsource/ibm-plex-sans/400.css';
import '@fontsource/ibm-plex-sans/500.css';
import '@fontsource/ibm-plex-sans/600.css';
import '@fontsource/jetbrains-mono/400.css';
import '@fontsource/jetbrains-mono/500.css';
import { App } from './App';
import type { AuthFailure } from './auth/authFailure';
import { bootstrapAuth } from './auth/authProvider';
import { AppSplash } from './layout/AppSplash';
import { createAppRouter } from './routing/router';
import { AppProviders } from './shared/providers/AppProviders';

const rootElement = document.getElementById('root');

if (!rootElement) {
  throw new Error('Root element was not found. Ensure index.html contains a div with id="root".');
}

const root = ReactDOM.createRoot(rootElement);

const renderApp = () => {
  const router = createAppRouter();
  root.render(
    <React.StrictMode>
      <AppProviders>
        <App router={router} />
      </AppProviders>
    </React.StrictMode>,
  );
};

/**
 * Nothing from `AppProviders` wraps the splash: the deploy-lock and ArgoCD-status
 * providers start polling the API on mount, which must not happen before a token
 * exists. `AppSplash` carries its own theme.
 *
 * @param message - status line to show beneath the logo.
 * @param error - authentication failure to show beneath the panel. Supplying one
 * makes the screen terminal: it also offers the only retry, so a misconfigured
 * provider is explained once instead of being redirected to again.
 */
const renderSplash = (message: string, error?: AuthFailure) => {
  root.render(
    <React.StrictMode>
      <AppSplash
        message={message}
        error={error}
        // A reload re-runs this whole bootstrap, which is exactly what retrying a
        // sign-in means; there is no partial state worth preserving.
        onRetry={error ? () => window.location.reload() : undefined}
      />
    </React.StrictMode>,
  );
};

// The OIDC callback is processed BEFORE the router is created: its `/` redirect strips
// `?code=...&state=...`, and losing those restarts the sign-in in a loop. The status line
// starts neutral because only `/api/v1/config` tells whether a sign-in is involved at all.
renderSplash('Loading…');
bootstrapAuth({ onOidcEnabled: () => renderSplash('Signing in…') })
  .then(failure => {
    // A reported failure keeps the app unmounted: mounting it runs checkAuth, which
    // would head straight back to the provider that just failed.
    if (failure) {
      renderSplash('Sign-in failed', failure);
      return;
    }
    renderApp();
  })
  .catch(error => {
    // Only for a throw bootstrapAuth does not describe. Rendering still happens —
    // checkAuth re-runs the same path on mount — so it cannot strand the loading
    // screen.
    console.warn('[auth] Authentication bootstrap rejected; rendering anyway.', error);
    renderApp();
  });
