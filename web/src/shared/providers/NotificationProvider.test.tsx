import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { NotificationProvider, useNotify } from './NotificationProvider';

const Trigger = ({ message, type }: { message: string; type?: 'info' | 'error' | 'warning' | 'success' }) => {
  const notify = useNotify();
  return <button onClick={() => notify(message, { type })}>notify {message}</button>;
};

const renderWithTriggers = (...triggers: Array<{ message: string; type?: 'info' | 'error' }>) =>
  render(
    <NotificationProvider>
      {triggers.map(trigger => (
        <Trigger key={trigger.message} {...trigger} />
      ))}
    </NotificationProvider>,
  );

describe('NotificationProvider', () => {
  it('shows a notification as an alert of its type', async () => {
    renderWithTriggers({ message: 'saved', type: 'error' });

    await userEvent.click(screen.getByRole('button', { name: 'notify saved' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('saved');
    expect(alert.className).toMatch(/MuiAlert-colorError/);
  });

  it('defaults to the info type', async () => {
    renderWithTriggers({ message: 'hello' });

    await userEvent.click(screen.getByRole('button', { name: 'notify hello' }));

    expect((await screen.findByRole('alert')).className).toMatch(/MuiAlert-colorInfo/);
  });

  it('replaces a network error with help on reaching the API', async () => {
    renderWithTriggers({ message: 'Network error', type: 'error' });

    await userEvent.click(screen.getByRole('button', { name: 'notify Network error' }));

    expect(await screen.findByText(/Unable to reach the Argo Watcher API/i)).toBeInTheDocument();
  });

  describe('auto-hide', () => {
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
    });
    afterEach(() => {
      vi.useRealTimers();
    });

    it('hides an ordinary notification after four seconds', async () => {
      renderWithTriggers({ message: 'saved' });
      fireEvent.click(screen.getByRole('button', { name: 'notify saved' }));
      expect(await screen.findByText('saved')).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });

      await waitFor(() => expect(screen.queryByText('saved')).not.toBeInTheDocument());
    });

    // The help is the only on-screen explanation of an unreachable backend.
    it('keeps the network error help until it is closed', async () => {
      renderWithTriggers({ message: 'Network error', type: 'error' });
      fireEvent.click(screen.getByRole('button', { name: 'notify Network error' }));
      expect(await screen.findByText(/Unable to reach the Argo Watcher API/i)).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000);
      });
      // A second step, so an exit transition started by the first one would finish.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1000);
      });

      expect(screen.getByText(/Unable to reach the Argo Watcher API/i)).toBeInTheDocument();
    });
  });

  // One at a time: a second notification waits for the first to close, it does not replace it.
  it('shows queued notifications one after another', async () => {
    renderWithTriggers({ message: 'first' }, { message: 'second' });

    await userEvent.click(screen.getByRole('button', { name: 'notify first' }));
    await userEvent.click(screen.getByRole('button', { name: 'notify second' }));

    expect(await screen.findByText('first')).toBeInTheDocument();
    expect(screen.queryByText('second')).not.toBeInTheDocument();

    await act(async () => {
      screen.getByRole('button', { name: /close/i }).click();
    });

    expect(await screen.findByText('second')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText('first')).not.toBeInTheDocument());
  });

  // A list refreshing against a dead server fails every 30 seconds, and this help stays open.
  it('queues the network error help once', async () => {
    renderWithTriggers({ message: 'Network error', type: 'error' }, { message: 'saved' });
    const fail = screen.getByRole('button', { name: 'notify Network error' });

    await userEvent.click(fail);
    await userEvent.click(fail);
    await userEvent.click(screen.getByRole('button', { name: 'notify saved' }));
    await userEvent.click(fail);
    await userEvent.click(screen.getByRole('button', { name: /close/i }));

    expect(await screen.findByText('saved')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: /close/i }));
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());

    await userEvent.click(fail);
    expect(await screen.findByText(/Unable to reach the Argo Watcher API/i)).toBeInTheDocument();
  });

  it('refuses to be used outside its provider', () => {
    const Orphan = () => {
      useNotify();
      return null;
    };
    expect(() => render(<Orphan />)).toThrow(/NotificationProvider/);
  });
});
