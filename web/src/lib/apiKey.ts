import { useSyncExternalStore } from "react";

// The API key lives in localStorage so it survives reloads. That is fine for
// a demo; the strict Content-Security-Policy served with the app keeps
// injected scripts from reading it.
const storageKey = "url-shortener:api-key";
const listeners = new Set<() => void>();

export function getApiKey(): string {
  try {
    return localStorage.getItem(storageKey) ?? "";
  } catch {
    // Storage can be blocked, for example in some private windows.
    return "";
  }
}

export function setApiKey(key: string): void {
  try {
    if (key) {
      localStorage.setItem(storageKey, key);
    } else {
      localStorage.removeItem(storageKey);
    }
  } catch {
    // Nothing to do; the key simply will not be remembered.
  }
  for (const notify of listeners) notify();
}

function subscribe(notify: () => void): () => void {
  listeners.add(notify);
  // Keeps other tabs in sync.
  const onStorage = (e: StorageEvent) => {
    if (e.key === storageKey) notify();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(notify);
    window.removeEventListener("storage", onStorage);
  };
}

export function useApiKey(): string {
  return useSyncExternalStore(subscribe, getApiKey, () => "");
}
