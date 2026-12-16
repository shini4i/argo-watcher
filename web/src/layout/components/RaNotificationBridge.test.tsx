import { render, waitFor } from '@testing-library/react';
import { NotificationContextProvider, TestTranslationProvider, useNotify as useRaNotify } from 'ra-core';
import { useEffect } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { RaNotificationBridge } from './RaNotificationBridge';

const { notify } = vi.hoisted(() => ({ notify: vi.fn() }));
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => notify }));

/** Queues notifications through react-admin's own `useNotify`, as its list controller does. */
type RaMessage = { message: string; type?: string; messageArgs?: Record<string, string> };

const RaSender = ({ messages }: { messages: RaMessage[] }) => {
  const raNotify = useRaNotify();
  useEffect(() => {
    messages.forEach(({ message, type, messageArgs }) => raNotify(message, { type: type as 'info', messageArgs }));
    // Sends once on mount.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return null;
};

// Like react-admin's own translator, it returns an unknown key as is.
const translate = (key: string, args?: { name?: string }) => {
  if (key === 'ra.notification.http_error') return 'Server communication error';
  if (key === 'app.greeting') return `hello ${args?.name}`;
  return key;
};

// The real provider, because its `takeNotification` reads the queue from its last render.
const renderBridge = (messages: RaMessage[]) =>
  render(
    <TestTranslationProvider translate={translate}>
      <NotificationContextProvider>
        <RaSender messages={messages} />
        <RaNotificationBridge />
      </NotificationContextProvider>
    </TestTranslationProvider>,
  );

describe('RaNotificationBridge', () => {
  beforeEach(() => {
    notify.mockReset();
  });

  it('forwards every queued react-admin notification once, in order, with its type', async () => {
    renderBridge([
      { message: 'first', type: 'error' },
      { message: 'second', type: 'warning' },
    ]);

    await waitFor(() => expect(notify).toHaveBeenCalledTimes(2));
    expect(notify).toHaveBeenNthCalledWith(1, 'first', { type: 'error' });
    expect(notify).toHaveBeenNthCalledWith(2, 'second', { type: 'warning' });
  });

  it('translates a react-admin message key', async () => {
    renderBridge([{ message: 'ra.notification.http_error', type: 'error' }]);

    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));
    expect(notify).toHaveBeenCalledWith('Server communication error', { type: 'error' });
  });

  it('passes the message arguments to the translation', async () => {
    renderBridge([{ message: 'app.greeting', type: 'info', messageArgs: { name: 'jane' } }]);

    await waitFor(() => expect(notify).toHaveBeenCalledWith('hello jane', { type: 'info' }));
  });

  it('treats an unknown type as info', async () => {
    renderBridge([{ message: 'hello', type: 'undefined-type' }]);

    await waitFor(() => expect(notify).toHaveBeenCalledWith('hello', { type: 'info' }));
  });

  it('renders nothing itself', () => {
    const { container } = renderBridge([]);
    expect(container).toBeEmptyDOMElement();
  });
});
