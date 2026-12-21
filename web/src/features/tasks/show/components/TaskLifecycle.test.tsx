import { render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TaskLifecycle } from './TaskLifecycle';

const now = () => Math.floor(Date.now() / 1000);

const renderLifecycle = (overrides: Partial<Parameters<typeof TaskLifecycle>[0]> = {}) =>
  render(
    <TaskLifecycle
      createdLabel="12:00:00"
      created={now() - 240}
      terminalLabel="Deployed"
      terminalLabelColor="#00aa00"
      terminalTime="12:01:00"
      terminalTimestamp={now() - 180}
      durationSeconds={60}
      isRunning={false}
      {...overrides}
    />,
  );

describe('TaskLifecycle', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-04-27T12:05:00Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('labels the terminal stop with its time and how long ago it was', () => {
    renderLifecycle();
    expect(screen.getByText(/12:01:00 · 3 minutes ago/)).toBeInTheDocument();
  });

  it('labels the terminal stop with the bare time when it has no timestamp', () => {
    renderLifecycle({ terminalTimestamp: null });
    expect(screen.getByText('12:01:00')).toBeInTheDocument();
  });

  it('labels the terminal stop as in progress while the task runs', () => {
    renderLifecycle({ isRunning: true, terminalTime: undefined });
    expect(screen.getByText('in progress')).toBeInTheDocument();
  });
});
