import { useCallback, useRef } from "react";

/**
 * Hands out an Idempotency-Key for a form submission. The same key is
 * reused until the submission succeeds or the input changes, so pressing
 * the button again after a timeout cannot create a duplicate.
 */
export function useIdempotencyKey() {
  const key = useRef<string | null>(null);
  const get = useCallback(() => (key.current ??= crypto.randomUUID()), []);
  const reset = useCallback(() => {
    key.current = null;
  }, []);
  return { get, reset };
}
