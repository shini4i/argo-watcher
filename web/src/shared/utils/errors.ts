import { HttpError } from '../../data/httpError';

export interface NormalizedError {
  message: string;
  status?: number;
  details?: unknown;
}

const isHttpError = (error: unknown): error is HttpError =>
  typeof error === 'object' && error !== null && 'status' in error && 'message' in error;

/** Accepts anything thrown — HttpError, Error, string, or an unrecognised value. */
export const normalizeError = (error: unknown): NormalizedError => {
  if (isHttpError(error)) {
    return {
      message: error.message,
      status: error.status,
      details: error.body,
    };
  }

  if (error instanceof Error) {
    return {
      message: error.message,
    };
  }

  if (typeof error === 'string') {
    return { message: error };
  }

  return {
    message: 'An unexpected error occurred',
    details: error,
  };
};
