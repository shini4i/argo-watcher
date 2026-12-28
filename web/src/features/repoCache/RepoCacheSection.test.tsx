import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createQueryClientWrapper } from '../../test/queryClientWrapper';
import { RepoCacheSection } from './RepoCacheSection';
import { listRepoCaches, purgeRepoCache, type RepoCacheReplica } from './repoCacheService';

const notifyMock = vi.fn();
vi.mock('../../shared/providers/NotificationProvider', () => ({ useNotify: () => notifyMock }));
vi.mock('./repoCacheService', () => ({ listRepoCaches: vi.fn(), purgeRepoCache: vi.fn() }));

const GiB = 1024 ** 3;

const replica = (name: string, overrides: Partial<RepoCacheReplica> = {}): RepoCacheReplica => ({
  name,
  usage: { total_bytes: GiB, used_bytes: 0, available_bytes: GiB, repos: 1 },
  purge_pending: false,
  last_purge: null,
  ...overrides,
});

const renderSection = () => render(<RepoCacheSection />, { wrapper: createQueryClientWrapper().wrapper });

describe('RepoCacheSection', () => {
  beforeEach(() => {
    notifyMock.mockReset();
    vi.mocked(purgeRepoCache).mockReset().mockResolvedValue(undefined);
    vi.mocked(listRepoCaches).mockReset().mockResolvedValue([replica('aw-0'), replica('aw-1')]);
  });

  describe('with a single instance', () => {
    beforeEach(() => {
      vi.mocked(listRepoCaches).mockResolvedValue([replica('aw-0')]);
    });

    it('shows one unnamed volume and no fleet-wide button', async () => {
      renderSection();

      expect(await screen.findByRole('button', { name: 'Purge' })).toBeEnabled();
      expect(screen.getByRole('progressbar', { name: 'Repository cache volume usage' })).toBeInTheDocument();
      expect(screen.queryByText('aw-0')).toBeNull();
      expect(screen.queryByRole('button', { name: 'Purge all' })).toBeNull();
    });

    it('purges after a confirmation that names no replica', async () => {
      const user = userEvent.setup();
      renderSection();

      await user.click(await screen.findByRole('button', { name: 'Purge' }));
      expect(screen.getByText(/^This deletes every cached GitOps clone\. /)).toBeInTheDocument();
      expect(purgeRepoCache).not.toHaveBeenCalled();
      await user.click(screen.getByRole('button', { name: 'Purge cache' }));

      expect(purgeRepoCache).toHaveBeenCalledExactlyOnceWith('aw-0');
    });
  });

  it('lists every running replica with its own volume', async () => {
    renderSection();

    for (const name of ['aw-0', 'aw-1']) {
      expect(await screen.findByText(name)).toBeInTheDocument();
      expect(
        screen.getByRole('progressbar', { name: `Repository cache volume usage on ${name}` }),
      ).toBeInTheDocument();
    }
  });

  it.each([
    ['Purge aw-1', 'aw-1', /clone on aw-1\./],
    ['Purge all', undefined, /clone on every running replica\./],
  ])('%s purges what it says', async (button, target, scope) => {
    const user = userEvent.setup();
    renderSection();

    await user.click(await screen.findByRole('button', { name: button }));
    expect(screen.getByText(scope)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    expect(purgeRepoCache).toHaveBeenCalledExactlyOnceWith(target);
    expect(notifyMock).toHaveBeenCalledWith('Repository cache purge requested.', { type: 'info' });
    await waitFor(() => expect(listRepoCaches).toHaveBeenCalledTimes(2));
  });

  it.each(['Cancel', 'Escape'])('purges nothing after %s', async way => {
    const user = userEvent.setup();
    renderSection();

    await user.click(await screen.findByRole('button', { name: 'Purge all' }));
    if (way === 'Cancel') {
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
    } else {
      await user.keyboard('{Escape}');
    }

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(purgeRepoCache).not.toHaveBeenCalled();
  });

  it('disables the dialog while the request runs and closes it afterwards', async () => {
    let finish: () => void = () => undefined;
    vi.mocked(purgeRepoCache).mockReturnValue(new Promise(resolve => { finish = resolve; }));
    const user = userEvent.setup();
    renderSection();

    await user.click(await screen.findByRole('button', { name: 'Purge all' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByRole('button', { name: 'Purge cache' })).toBeDisabled();
    expect(dialog.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    finish();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('shows the reason the server refused the purge and closes the dialog', async () => {
    vi.mocked(purgeRepoCache).mockRejectedValue(new Error('purge refused: deployments are in progress'));
    const user = userEvent.setup();
    renderSection();

    await user.click(await screen.findByRole('button', { name: 'Purge aw-0' }));
    await user.click(screen.getByRole('button', { name: 'Purge cache' }));

    expect(notifyMock).toHaveBeenCalledWith('purge refused: deployments are in progress', { type: 'error' });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('follows a pending purge to its outcome', async () => {
    const finished = { finished_at: '2026-01-01T00:00:00Z', removed: 2, failed: false };
    vi.mocked(listRepoCaches)
      .mockResolvedValueOnce([replica('aw-0', { purge_pending: true }), replica('aw-1')])
      .mockResolvedValue([replica('aw-0', { last_purge: finished }), replica('aw-1')]);
    renderSection();

    expect(await screen.findByRole('button', { name: 'Purge aw-0' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Purge aw-1' })).toBeEnabled();

    expect(
      await screen.findByText('The last purge removed 2 cached repositories.', {}, { timeout: 3000 }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Purge aw-0' })).toBeEnabled();
  });

  it.each([
    ['enabled while one replica is still idle', false],
    ['disabled once every replica is pending', true],
  ])('keeps Purge all %s', async (_name, bothPending) => {
    vi.mocked(listRepoCaches).mockResolvedValue([
      replica('aw-0', { purge_pending: true }),
      replica('aw-1', { purge_pending: bothPending }),
    ]);
    renderSection();

    const purgeAll = await screen.findByRole('button', { name: 'Purge all' });
    expect(purgeAll.hasAttribute('disabled')).toBe(bothPending);
  });

  it('points at the log of a replica whose purge failed', async () => {
    const failed = { finished_at: '2026-01-01T00:00:00Z', removed: 0, failed: true };
    vi.mocked(listRepoCaches).mockResolvedValue([replica('aw-0', { last_purge: failed })]);
    renderSection();

    expect(
      await screen.findByText("The last purge failed. The reason is in this replica's log."),
    ).toBeInTheDocument();
  });

  it('keeps a replica that cannot read its volume purgeable', async () => {
    vi.mocked(listRepoCaches).mockResolvedValue([replica('aw-0', { usage: null }), replica('aw-1')]);
    renderSection();

    expect(await screen.findByText('Volume usage is unavailable.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Purge aw-0' })).toBeEnabled();
  });

  it('says the usage is unavailable before any replica has reported', async () => {
    vi.mocked(listRepoCaches).mockResolvedValue([]);
    renderSection();

    expect(await screen.findByText('Volume usage is unavailable.')).toBeInTheDocument();
  });

  it('says the usage is unavailable when the list cannot be read', async () => {
    vi.mocked(listRepoCaches).mockRejectedValue(new Error('internal error'));
    renderSection();

    expect(await screen.findByText('Volume usage is unavailable.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Purge/ })).toBeNull();
  });
});
