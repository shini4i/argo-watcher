import { HttpError } from './httpError';
import { getAccessToken, getTokenVersion } from '../auth/tokenStore';

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL ?? '';

const DEFAULT_HEADERS: Record<string, string> = {
  Accept: 'application/json',
};

/**
 * Hard ceiling on how long a single request may stay in flight before it is
 * aborted. Without it a degraded backend leaves the UI stuck in its loading
 * skeleton; aborting surfaces the failure so the caller can
 * render an honest error state instead.
 */
export const REQUEST_TIMEOUT_MS = 30_000;

type HttpMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';

export interface HttpClientOptions {
  method?: HttpMethod;
  headers?: HeadersInit;
  body?: unknown;
}

export interface HttpResponse<T> {
  /** Parsed JSON payload or undefined when the response has no body. */
  data: T | undefined;
  status: number;
  headers: Headers;
}

const joinUrl = (base: string, path: string): string => {
  const normalizedBase = base.endsWith('/') ? base.slice(0, -1) : base;
  const normalizedPath = path.startsWith('/') ? path : `/${path}`;
  return `${normalizedBase}${normalizedPath}`;
};

const normalizeHeaders = (headers?: HeadersInit): Record<string, string> => {
  if (!headers) {
    return {};
  }

  if (headers instanceof Headers) {
    return Object.fromEntries(headers.entries());
  }

  if (Array.isArray(headers)) {
    return Object.fromEntries(headers);
  }

  return { ...headers };
};

const buildRequestInit = (options: HttpClientOptions): RequestInit => {
  const method = options.method ?? 'GET';
  const headers = { ...DEFAULT_HEADERS, ...normalizeHeaders(options.headers) };
  const token = getAccessToken();
  if (token && !headers.Authorization) {
    headers.Authorization = `Bearer ${token}`;
    if (!headers['Oidc-Authorization']) {
      headers['Oidc-Authorization'] = `Bearer ${token}`;
    }
  } else if (token && headers.Authorization && !headers['Oidc-Authorization']) {
    headers['Oidc-Authorization'] = headers.Authorization;
  }

  // Browsers keep the custom Oidc-Authorization header across a cross-origin redirect,
  // so following one could hand the access token to another host.
  const init: RequestInit = { method, headers, redirect: 'error' };

  if (options.body !== undefined && method !== 'GET') {
    headers['Content-Type'] = headers['Content-Type'] ?? 'application/json';
    init.body = typeof options.body === 'string' ? options.body : JSON.stringify(options.body);
  }

  return init;
};

/** Returns undefined for a non-JSON or empty body; throws HttpError on malformed JSON. */
const parseJson = async <T>(response: Response): Promise<T | undefined> => {
  const contentType = response.headers.get('Content-Type') ?? '';
  if (!contentType.includes('application/json')) {
    return undefined;
  }

  const text = await response.text();
  if (!text) {
    return undefined;
  }

  try {
    return JSON.parse(text) as T;
  } catch (error) {
    throw new HttpError('Failed to parse server response', response.status, { cause: error });
  }
};

/**
 * Reads the server's explanation from an error body of unvalidated shape: `status`
 * says what was refused and `error` why, unless `status` already carries the reason.
 */
const describeErrorBody = (body: unknown): string | undefined => {
  if (typeof body !== 'object' || body === null) {
    return undefined;
  }

  const status = 'status' in body && typeof body.status === 'string' ? body.status : '';
  const error = 'error' in body && typeof body.error === 'string' ? body.error : '';
  if (status && error && !status.includes(error)) {
    return `${status}: ${error}`;
  }
  return status || error || undefined;
};

const buildHttpError = (response: Response, body: unknown, tokenVersion: number): HttpError =>
  new HttpError(
    describeErrorBody(body) ?? (response.statusText || 'Request failed'),
    response.status,
    body,
    tokenVersion,
  );

/**
 * Wrapper around fetch that injects auth headers and normalizes error handling.
 * A redirect response is refused and reported as a network error.
 */
export const httpClient = async <T>(path: string, options: HttpClientOptions = {}): Promise<HttpResponse<T>> => {
  const url = joinUrl(API_BASE_URL, path);
  const requestInit = buildRequestInit(options);
  const tokenVersion = getTokenVersion();

  const controller = new AbortController();
  requestInit.signal = controller.signal;
  const timeoutId = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS);

  let response: Response;
  try {
    response = await fetch(url, requestInit);
  } catch (error) {
    if (error instanceof HttpError) {
      throw error;
    }

    if (error && typeof error === 'object' && (error as { name?: string }).name === 'AbortError') {
      throw new HttpError('Request timed out', 0, { cause: error });
    }

    throw new HttpError('Network error', 0, { cause: error });
  } finally {
    clearTimeout(timeoutId);
  }

  const data = await parseJson<T>(response);

  if (!response.ok) {
    throw buildHttpError(response, data, tokenVersion);
  }

  return {
    data,
    status: response.status,
    headers: response.headers,
  };
};

/** Serializes REST query parameters, omitting empty values and repeating the key of a list. */
export const buildQueryString = (
  params: Record<string, string | number | boolean | readonly string[] | undefined>,
) => {
  const searchParams = new URLSearchParams();

  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') {
      continue;
    }

    if (typeof value === 'object') {
      value.forEach(item => searchParams.append(key, item));
      continue;
    }

    searchParams.append(key, String(value));
  }

  const query = searchParams.toString();
  return query ? `?${query}` : '';
};
