import createClient from 'openapi-fetch';
import type { paths } from './schema';
import type { Problem } from './types';

/**
 * Typed client for the money-money API. Paths are relative (`/v1/...`): Vite proxies them in
 * development and nginx in Docker. `fetch` is resolved on every call so tests can stub it.
 */
export const api = createClient<paths>({
  baseUrl: typeof window !== 'undefined' ? window.location.origin : '',
  fetch: (request: Request) => globalThis.fetch(request),
});

/** An API failure: an HTTP error with its RFC 9457 problem body, or status 0 for a network error. */
export class ApiError extends Error {
  readonly status: number;
  readonly problem?: Problem;

  constructor(status: number, problem?: Problem, message?: string) {
    super(message ?? problem?.title ?? `HTTP ${status}`);
    this.name = 'ApiError';
    this.status = status;
    this.problem = problem;
  }
}

function asProblem(body: unknown): Problem | undefined {
  if (body && typeof body === 'object' && 'code' in body && typeof (body as { code: unknown }).code === 'string') {
    return body as Problem;
  }
  return undefined;
}

interface FetchResult<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

/**
 * Awaits an openapi-fetch call and either returns the data with the response (for headers such as
 * ETag or Idempotent-Replay) or throws an ApiError.
 */
export async function call<T>(request: Promise<FetchResult<T>>): Promise<{ data: T; response: Response }> {
  let result: FetchResult<T>;
  try {
    result = await request;
  } catch (err) {
    throw new ApiError(0, undefined, err instanceof Error ? err.message : 'Network error');
  }
  const { data, error, response } = result;
  if (!response.ok || error !== undefined) {
    throw new ApiError(response.status, asProblem(error));
  }
  return { data: data as T, response };
}

/** True when the server answered a money POST from its idempotency store (nothing moved again). */
export function isReplay(response: Response): boolean {
  return response.headers.get('Idempotent-Replay') === 'true';
}

/** `If-Match` value for an account version, in the quoted ETag form the server returns. */
export function ifMatch(version: number): string {
  return `"${version}"`;
}
