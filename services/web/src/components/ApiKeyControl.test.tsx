import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { ApiKeyControl, ApiKeyControlView } from "./ApiKeyControl";

describe("ApiKeyControl", () => {
  it("renders a collapsed key form when no key is saved", () => {
    const html = renderToStaticMarkup(
      <ApiKeyControlView hasKey={false} onSave={() => {}} onClear={() => {}} />,
    );
    expect(html).toContain("API key");
    expect(html).toContain('type="password"');
    expect(html).toContain('name="api_key"');
    expect(html).toContain("Paste key from API_KEYS");
    expect(html).toContain(">Save</button>");
    expect(html).toContain("Read-only keys can view data but not save changes.");
    expect(html).not.toContain(">Clear</button>");
  });

  it("shows the saved state and a clear action when a key exists", () => {
    const html = renderToStaticMarkup(
      <ApiKeyControlView hasKey onSave={() => {}} onClear={() => {}} />,
    );
    expect(html).toContain("key saved");
    expect(html).toContain('class="pill ok"');
    expect(html).toContain(">Clear</button>");
  });

  it("renders its stateful wrapper during SSR without browser storage", () => {
    const html = renderToStaticMarkup(<ApiKeyControl />);
    expect(html).toContain("API key");
    expect(html).not.toContain("key saved");
    expect(html).not.toContain(">Clear</button>");
  });
});
