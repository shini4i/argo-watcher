/** A failed API request. `status` is the HTTP status, or 0 when no response arrived. */
export class HttpError extends Error {
  readonly status: number;
  /** The parsed response body, or whatever else explains the failure. */
  readonly body: unknown;
  /** `getTokenVersion()` as the request was sent; set when the server answered with an error. */
  readonly tokenVersion?: number;

  constructor(message: string, status: number, body: unknown = null, tokenVersion?: number) {
    super(message);
    this.name = 'HttpError';
    this.status = status;
    this.body = body;
    this.tokenVersion = tokenVersion;
  }
}

/** True for a 401 or 403: the server refused the credential, or its absence. */
export const isAccessDenied = (error: unknown): error is { status: number; tokenVersion?: number } => {
  const status = (error as { status?: number } | null | undefined)?.status;
  return status === 401 || status === 403;
};
