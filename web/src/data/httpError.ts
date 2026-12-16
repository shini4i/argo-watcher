/** A failed API request. `status` is the HTTP status, or 0 when no response arrived. */
export class HttpError extends Error {
  readonly status: number;
  /** The parsed response body, or whatever else explains the failure. */
  readonly body: unknown;

  constructor(message: string, status: number, body: unknown = null) {
    super(message);
    this.name = 'HttpError';
    this.status = status;
    this.body = body;
  }
}
