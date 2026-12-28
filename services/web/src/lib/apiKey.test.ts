import { afterEach, describe, expect, it, vi } from "vitest";
import { api, downloadRunExport } from "../api";
import {
  API_KEY_STORAGE,
  authHeaders,
  readApiKey,
  writeApiKey,
  type KeyStorage,
} from "./apiKey";

function memoryStorage(): KeyStorage & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    getItem: (k) => data.get(k) ?? null,
    setItem: (k, v) => {
      data.set(k, v);
    },
    removeItem: (k) => {
      data.delete(k);
    },
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("api key storage", () => {
  it("reads, trims, persists and clears keys", () => {
    const store = memoryStorage();
    expect(readApiKey(store)).toBe("");
    expect(writeApiKey("  secret-key-0123456789  ", store)).toBe(true);
    expect(store.data.get(API_KEY_STORAGE)).toBe("secret-key-0123456789");
    expect(readApiKey(store)).toBe("secret-key-0123456789");
    expect(writeApiKey("   ", store)).toBe(true);
    expect(store.data.has(API_KEY_STORAGE)).toBe(false);
    expect(readApiKey(store)).toBe("");
  });

  it("tolerates missing or throwing storage", () => {
    const broken: KeyStorage = {
      getItem: () => {
        throw new Error("denied");
      },
      setItem: () => {
        throw new Error("denied");
      },
      removeItem: () => {
        throw new Error("denied");
      },
    };
    expect(readApiKey(null)).toBe("");
    expect(writeApiKey("x", null)).toBe(false);
    expect(readApiKey(broken)).toBe("");
    expect(writeApiKey("x", broken)).toBe(false);
    // Node/SSR has no localStorage: helpers must not throw.
    expect(readApiKey()).toBe("");
    expect(writeApiKey("anything")).toBe(false);
  });
});

describe("authHeaders", () => {
  it("adds a bearer token while preserving caller headers", () => {
    const h = authHeaders({ "Content-Type": "application/json" }, "  key-0123456789 ");
    expect(h.get("Authorization")).toBe("Bearer key-0123456789");
    expect(h.get("Content-Type")).toBe("application/json");
  });

  it("does not override an explicit Authorization header", () => {
    const h = authHeaders({ Authorization: "Bearer caller-key" }, "stored-key");
    expect(h.get("Authorization")).toBe("Bearer caller-key");
  });

  it("omits Authorization when no key is available", () => {
    const h = authHeaders({ "Content-Type": "text/csv" }, "");
    expect(h.has("Authorization")).toBe(false);
    expect(h.get("Content-Type")).toBe("text/csv");
  });
});

describe("api client auth", () => {
  it("sends the stored key on requests and preserves request headers", async () => {
    const store = memoryStorage();
    vi.stubGlobal("localStorage", store);
    writeApiKey("stored-key-0123456789", store);
    const fetchMock = vi.fn().mockImplementation(() =>
      Promise.resolve(
        new Response(JSON.stringify({ name: "MarketPulse", auth_enabled: true }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    );
    vi.stubGlobal("fetch", fetchMock);

    const meta = await api.meta();
    expect(meta.auth_enabled).toBe(true);
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    const headers = init.headers as Headers;
    expect(headers.get("Authorization")).toBe("Bearer stored-key-0123456789");

    fetchMock.mockClear();
    await api.importBars("NIFTY", "ts,close\n1,2\n");
    const [, init2] = fetchMock.mock.calls[0] as [string, RequestInit];
    const headers2 = init2.headers as Headers;
    expect(headers2.get("Authorization")).toBe("Bearer stored-key-0123456789");
    expect(headers2.get("Content-Type")).toBe("text/csv");
  });

  it("surfaces API auth error messages", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ error: "missing API key" }), {
          status: 401,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    );
    await expect(api.meta()).rejects.toThrow("missing API key");
  });

  it("downloads exports with auth and a parsed filename", async () => {
    const store = memoryStorage();
    vi.stubGlobal("localStorage", store);
    writeApiKey("reader-key-0123456789", store);
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: {
          "Content-Type": "application/json",
          "Content-Disposition": 'attachment; filename="run-run-4.json"',
        },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const createObjectURL = vi.fn(() => "blob:run");
    const revokeObjectURL = vi.fn();
    vi.stubGlobal("URL", { createObjectURL, revokeObjectURL });
    const anchor = {
      href: "",
      download: "",
      click: vi.fn(),
      remove: vi.fn(),
    };
    const appendChild = vi.fn();
    vi.stubGlobal("document", {
      createElement: vi.fn(() => anchor),
      body: { appendChild },
    });

    await downloadRunExport("run-4", "json");
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/v1/backtests/run-4/export?format=json");
    expect((init.headers as Headers).get("Authorization")).toBe("Bearer reader-key-0123456789");
    expect(anchor.download).toBe("run-run-4.json");
    expect(anchor.href).toBe("blob:run");
    expect(anchor.click).toHaveBeenCalledOnce();
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:run");
  });

  it("reports export errors without creating a download", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ error: "API key is read-only" }), {
          status: 403,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    );
    await expect(downloadRunExport("run-4", "csv", "read-key")).rejects.toThrow(
      "API key is read-only",
    );
  });
});
