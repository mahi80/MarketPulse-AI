/** localStorage key holding the operator's API key (sent as a Bearer token). */
export const API_KEY_STORAGE = "mp_api_key";

export interface KeyStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

function defaultStorage(): KeyStorage | null {
  try {
    if (typeof localStorage === "undefined") return null;
    return localStorage;
  } catch {
    return null;
  }
}

/** Read the stored API key, trimmed; empty when none is saved or storage is unavailable. */
export function readApiKey(storage?: KeyStorage | null): string {
  const store = storage === undefined ? defaultStorage() : storage;
  if (!store) return "";
  try {
    return (store.getItem(API_KEY_STORAGE) ?? "").trim();
  } catch {
    return "";
  }
}

/** Persist a trimmed API key; a blank token clears the saved key. Never throws. */
export function writeApiKey(token: string, storage?: KeyStorage | null): boolean {
  const store = storage === undefined ? defaultStorage() : storage;
  if (!store) return false;
  const trimmed = token.trim();
  try {
    if (!trimmed) {
      store.removeItem(API_KEY_STORAGE);
    } else {
      store.setItem(API_KEY_STORAGE, trimmed);
    }
    return true;
  } catch {
    return false;
  }
}

/**
 * Merge API-key auth into request headers. An explicit Authorization header
 * already present on the base headers wins (useful for tests/callers).
 */
export function authHeaders(base?: HeadersInit, token?: string): Headers {
  const headers = new Headers(base);
  const key = (token === undefined ? readApiKey() : token).trim();
  if (key && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${key}`);
  }
  return headers;
}
