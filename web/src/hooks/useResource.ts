import { useCallback, useEffect, useEffectEvent, useState } from "react";

interface Loaded<T> {
  key: string;
  version: number;
  data?: T;
  error?: unknown;
}

export interface Resource<T> {
  /** The last data loaded for this key, kept while reloading. */
  data: T | undefined;
  error: unknown;
  loading: boolean;
  reload: () => void;
}

/**
 * Loads data for a key and loads it again whenever the key changes or
 * reload is called. Requests that are no longer needed are aborted.
 */
export function useResource<T>(
  key: string,
  load: (signal: AbortSignal) => Promise<T>,
): Resource<T> {
  const [state, setState] = useState<Loaded<T> | null>(null);
  const [version, setVersion] = useState(0);
  const run = useEffectEvent(load);

  useEffect(() => {
    const controller = new AbortController();
    run(controller.signal).then(
      (data) => {
        setState({ key, version, data });
      },
      (error: unknown) => {
        if (!controller.signal.aborted)
          setState((prev) => ({
            key,
            version,
            data: prev?.key === key ? prev.data : undefined,
            error,
          }));
      },
    );
    return () => {
      controller.abort();
    };
  }, [key, version]);

  const reload = useCallback(() => {
    setVersion((v) => v + 1);
  }, []);

  const sameKey = state?.key === key;
  return {
    data: sameKey ? state.data : undefined,
    error: sameKey && state.version === version ? state.error : undefined,
    loading: !(sameKey && state.version === version),
    reload,
  };
}
