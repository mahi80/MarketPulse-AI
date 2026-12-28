import { useState } from "react";
import { readApiKey, writeApiKey } from "../lib/apiKey";

export interface ApiKeyControlViewProps {
  hasKey: boolean;
  onSave: (token: string) => void;
  onClear: () => void;
}

/** Presentational API-key control; rendered in the top bar and SSR-tested. */
export function ApiKeyControlView({ hasKey, onSave, onClear }: ApiKeyControlViewProps) {
  const [value, setValue] = useState("");

  return (
    <details className="api-key">
      <summary className={`pill ${hasKey ? "ok" : "warn"}`}>
        {hasKey ? "key saved" : "API key"}
      </summary>
      <form
        className="api-key-form"
        onSubmit={(e) => {
          e.preventDefault();
          const trimmed = value.trim();
          if (!trimmed) return;
          onSave(trimmed);
          setValue("");
        }}
      >
        <label className="api-key-label" htmlFor="mp-api-key-input">
          API key
        </label>
        <input
          id="mp-api-key-input"
          name="api_key"
          type="password"
          autoComplete="off"
          placeholder="Paste key from API_KEYS"
          value={value}
          onChange={(e) => setValue(e.target.value)}
        />
        <div className="api-key-actions">
          <button className="btn small" type="submit" disabled={!value.trim()}>
            Save
          </button>
          {hasKey ? (
            <button className="btn ghost small" type="button" onClick={onClear}>
              Clear
            </button>
          ) : null}
        </div>
        <p className="hint">
          Stored in this browser only and sent as Authorization: Bearer. Read-only keys
          can view data but not save changes.
        </p>
      </form>
    </details>
  );
}

/** Stateful wrapper that persists the key and reloads so every panel re-fetches. */
export function ApiKeyControl() {
  const [hasKey, setHasKey] = useState(() => readApiKey() !== "");

  function save(token: string) {
    if (!writeApiKey(token)) return;
    setHasKey(readApiKey() !== "");
    if (typeof window !== "undefined") window.location.reload();
  }

  function clear() {
    writeApiKey("");
    setHasKey(false);
    if (typeof window !== "undefined") window.location.reload();
  }

  return <ApiKeyControlView hasKey={hasKey} onSave={save} onClear={clear} />;
}
