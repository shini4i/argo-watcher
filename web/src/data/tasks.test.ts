import { HttpError } from './httpError';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fetchTask, fetchTasks } from './tasks';

const httpClient = vi.fn();
vi.mock('./httpClient', async importOriginal => ({
  ...(await importOriginal<typeof import('./httpClient')>()),
  httpClient: (...args: unknown[]) => httpClient(...args),
}));

const answer = (data: unknown, status = 200) => Promise.resolve({ data, status, headers: {} as Headers });

const paramsOf = (url: string) => new URL(url, 'https://example.test').searchParams;

describe('fetchTask', () => {
  beforeEach(() => {
    httpClient.mockReset();
  });

  it('reads one task by id', async () => {
    httpClient.mockReturnValue(answer({ id: 'abc', app: 'demo' }));

    await expect(fetchTask('abc')).resolves.toEqual({ id: 'abc', app: 'demo' });
    expect(httpClient).toHaveBeenCalledWith('/api/v1/tasks/abc');
  });

  // The id comes from the page URL, so a crafted link must not choose the endpoint.
  it('keeps an id with path characters inside one path segment', async () => {
    httpClient.mockReturnValue(answer({ id: 'abc', app: 'demo' }));

    await fetchTask(String.raw`../../../%73wagger/%2e%2e%2F%5Cevil.example/?x#y`);

    expect(httpClient).toHaveBeenCalledWith(
      '/api/v1/tasks/..%2F..%2F..%2F%2573wagger%2F%252e%252e%252F%255Cevil.example%2F%3Fx%23y',
    );
  });

  // An empty 2xx is an intermediary answering, not a missing task.
  it('rejects an empty body as a transport failure', async () => {
    httpClient.mockReturnValue(answer(undefined));

    await expect(fetchTask('abc')).rejects.toMatchObject({ status: 0 });
  });

  it('rejects a body that reports an error, keeping the real status', async () => {
    httpClient.mockReturnValue(answer({ error: 'boom' }, 200));

    const failure = fetchTask('abc');
    await expect(failure).rejects.toBeInstanceOf(HttpError);
    await expect(failure).rejects.toMatchObject({ message: 'boom', status: 200 });
  });
});

describe('fetchTasks', () => {
  beforeEach(() => {
    httpClient.mockReset();
  });

  it('turns the page into limit and offset', async () => {
    httpClient.mockReturnValue(answer({ tasks: [], total: 0 }));

    await fetchTasks({ page: 3, perPage: 5, filter: { app: 'demo', from: 100, to: 200 } });

    const params = paramsOf(httpClient.mock.calls[0][0] as string);
    expect(params.get('limit')).toBe('5');
    expect(params.get('offset')).toBe('10');
    expect(params.get('app')).toBe('demo');
    expect(params.get('from_timestamp')).toBe('100');
    expect(params.get('to_timestamp')).toBe('200');
  });

  it.each([
    ['failed', ['failed', 'aborted', 'argocd is unavailable', 'cannot connect to database', 'failed to login to argocd']],
    ['aborted', ['aborted']],
    ['nonsense', []],
  ])('asks for the statuses behind the %s filter', async (status, sent) => {
    httpClient.mockReturnValue(answer({ tasks: [], total: 0 }));

    await fetchTasks({ page: 1, perPage: 5, filter: { status } });

    expect(paramsOf(httpClient.mock.calls[0][0] as string).getAll('status')).toEqual(sent);
  });

  it('returns the rows and a total that defaults to zero', async () => {
    httpClient.mockReturnValue(answer({ tasks: [{ id: '1' }] }));

    await expect(fetchTasks({ page: 1, perPage: 5, filter: {} })).resolves.toEqual({
      data: [{ id: '1' }],
      total: 0,
    });
  });

  it('rejects a body that reports an error rather than reporting no tasks', async () => {
    httpClient.mockReturnValue(answer({ tasks: null, error: 'failed to read tasks' }, 200));

    const failure = fetchTasks({ page: 1, perPage: 5, filter: {} });
    await expect(failure).rejects.toBeInstanceOf(HttpError);
    await expect(failure).rejects.toMatchObject({ message: 'failed to read tasks', status: 200 });
  });

  it('rejects an empty body rather than reporting no tasks', async () => {
    httpClient.mockReturnValue(answer(undefined));

    await expect(fetchTasks({ page: 1, perPage: 5, filter: {} })).rejects.toMatchObject({ status: 0 });
  });
});
