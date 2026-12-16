import { useEffect } from 'react';
import type { AlertColor } from '@mui/material';
import { useNotificationContext, useTranslate } from 'ra-core';
import { useNotify } from '../../shared/providers/NotificationProvider';

const TYPES: readonly AlertColor[] = ['error', 'warning', 'info', 'success'];

const toType = (type?: string): AlertColor =>
  TYPES.includes(type as AlertColor) ? (type as AlertColor) : 'info';

/**
 * @description Wired as react-admin's `notification` renderer, it moves every
 * notification react-admin queues (a failed task list read, for one) into the
 * app's own queue, translated. Renders nothing.
 */
export const RaNotificationBridge = () => {
  const { notifications, takeNotification } = useNotificationContext();
  const translate = useTranslate();
  const notify = useNotify();

  // One per run: `takeNotification` reads the queue from its last render, so a
  // loop would take the same notification forever. Taking one re-renders with the rest.
  useEffect(() => {
    const next = takeNotification();
    if (!next) {
      return;
    }
    const message =
      typeof next.message === 'string'
        ? translate(next.message, next.notificationOptions?.messageArgs)
        : String(next.message);
    notify(message, { type: toType(next.type) });
  }, [notifications, takeNotification, translate, notify]);

  return null;
};
