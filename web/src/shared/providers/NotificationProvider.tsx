import { createContext, useCallback, useContext, useState, type ReactNode } from 'react';
import { Alert, AlertTitle, Snackbar, type AlertColor } from '@mui/material';

const NETWORK_ERROR_MESSAGE = 'Network error';
const NETWORK_ERROR_HELP =
  'Unable to reach the Argo Watcher API. Ensure the backend container is running and reachable at VITE_API_BASE_URL (for example http://backend:8080 in docker-compose or http://localhost:8080 locally).';
const AUTO_HIDE_MS = 4000;

interface NotifyOptions {
  readonly type?: AlertColor;
}

interface Notification {
  readonly id: number;
  readonly message: string;
  readonly type: AlertColor;
}

type Notify = (message: string, options?: NotifyOptions) => void;

const NotifyContext = createContext<Notify | null>(null);

let nextId = 0;

/**
 * @description Holds the app's toast queue and shows it one notification at a
 * time, bottom centre. A "Network error" message is replaced by help on
 * reaching the API, stays until closed and is queued once.
 * @param children the tree that may call `useNotify`
 */
export const NotificationProvider = ({ children }: { children: ReactNode }) => {
  const [queue, setQueue] = useState<Notification[]>([]);
  const [open, setOpen] = useState(true);

  const notify = useCallback<Notify>((message, options) => {
    nextId += 1;
    const added: Notification = { id: nextId, message, type: options?.type ?? 'info' };
    setQueue(current =>
      message === NETWORK_ERROR_MESSAGE && current.some(queued => queued.message === message)
        ? current
        : [...current, added],
    );
  }, []);

  const close = useCallback(() => setOpen(false), []);

  // Dequeued after the exit transition, so the next toast slides in instead of swapping text.
  const handleExited = useCallback(() => {
    setQueue(current => current.slice(1));
    setOpen(true);
  }, []);

  const current = queue[0];
  const isNetworkError = current?.message === NETWORK_ERROR_MESSAGE;

  return (
    <NotifyContext.Provider value={notify}>
      {children}
      {current && (
        <Snackbar
          key={current.id}
          open={open}
          onClose={close}
          slotProps={{ transition: { onExited: handleExited } }}
          anchorOrigin={{ vertical: 'bottom', horizontal: 'center' }}
          autoHideDuration={isNetworkError ? null : AUTO_HIDE_MS}
          sx={theme => ({
            '&.MuiSnackbar-root': {
              bottom: `calc(${theme.spacing(12)} + env(safe-area-inset-bottom))`,
            },
          })}
        >
          <Alert
            severity={current.type}
            variant="filled"
            onClose={close}
            sx={{ minWidth: 320, alignItems: 'flex-start' }}
          >
            {isNetworkError && <AlertTitle>Network error</AlertTitle>}
            {isNetworkError ? NETWORK_ERROR_HELP : current.message}
          </Alert>
        </Snackbar>
      )}
    </NotifyContext.Provider>
  );
};

/**
 * @description Shows a toast through the nearest `NotificationProvider`.
 * @returns `notify(message, { type })`, where type defaults to `info`
 * @throws when rendered outside a `NotificationProvider`
 */
export const useNotify = (): Notify => {
  const notify = useContext(NotifyContext);
  if (!notify) {
    throw new Error('useNotify must be used inside a NotificationProvider');
  }
  return notify;
};
