import { useState } from 'react';
import { ApiError } from '../api/client';

/**
 * One Idempotency-Key per form instance.
 *
 * - The key is created lazily on the first submit and reused for every retry of that submission
 *   (double click, network error, 5xx, 503 fx_rate_unavailable), so the server never moves money twice.
 * - It is replaced only after a definitive answer: a success (2xx, including a 200 replay) or a 4xx
 *   that was shown to the user.
 * - If the user edits the form after an ambiguous failure and submits again, the old key is still
 *   sent. If the first attempt did land, the server answers 409 idempotency_key_reused instead of
 *   creating a second transfer, which is the safe outcome for money.
 */
export type Outcome = 'definitive' | 'retryable';

export function outcomeOf(error: unknown): Outcome {
  if (error === undefined || error === null) return 'definitive';
  if (error instanceof ApiError) {
    return error.status >= 400 && error.status < 500 ? 'definitive' : 'retryable';
  }
  // Network failure, abort, unexpected exception: the request may or may not have landed.
  return 'retryable';
}

export class IdempotencyKeeper {
  private key: string | null = null;
  private readonly generate: () => string;

  constructor(generate: () => string = () => crypto.randomUUID()) {
    this.generate = generate;
  }

  /** The key to send with the next submission. Stable until settle() sees a definitive outcome. */
  current(): string {
    if (this.key === null) this.key = this.generate();
    return this.key;
  }

  /** Call after every attempt with the error (or undefined on success). */
  settle(error?: unknown): void {
    if (outcomeOf(error) === 'definitive') this.key = null;
  }

  /** Forget the key, e.g. when the form is reset for a brand-new operation. */
  reset(): void {
    this.key = null;
  }

  /** The key currently held, if any. */
  peek(): string | null {
    return this.key;
  }
}

/** A keeper that lives as long as the component (the form instance). */
export function useIdempotencyKeeper(): IdempotencyKeeper {
  const [keeper] = useState(() => new IdempotencyKeeper());
  return keeper;
}
