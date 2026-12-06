import { describe, expect, it, vi } from "vitest";

import { API_BASE_URL, createApiClient, isProblem } from "./client";

function jsonResponse(body: unknown, status: number, contentType: string) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": contentType },
  });
}

describe("API-Client", () => {
  it("ruft /api/v1/version auf derselben Origin auf", async () => {
    const fetchMock = vi.fn<typeof globalThis.fetch>(async () =>
      jsonResponse({ api: "v1" }, 200, "application/json"),
    );
    const client = createApiClient({ fetch: fetchMock });

    const { data, error } = await client.GET("/version");

    expect(error).toBeUndefined();
    expect(data?.api).toBe("v1");
    const req = fetchMock.mock.calls[0]?.[0];
    if (!(req instanceof Request)) throw new Error("kein Request übergeben");
    expect(new URL(req.url).pathname).toBe(`${API_BASE_URL}/version`);
    expect(req.credentials).toBe("same-origin");
  });

  it("liefert Fehler als Problem-Objekt", async () => {
    const problem = {
      type: "about:blank",
      title: "Nicht gefunden",
      status: 404,
      code: "not_found",
    };
    const client = createApiClient({
      fetch: async () => jsonResponse(problem, 404, "application/problem+json"),
    });

    const { data, error } = await client.GET("/version");

    expect(data).toBeUndefined();
    expect(isProblem(error)).toBe(true);
  });

  it("erkennt Nicht-Problem-Werte", () => {
    expect(isProblem(null)).toBe(false);
    expect(isProblem("text")).toBe(false);
    expect(isProblem({ title: "x", status: 500 })).toBe(false);
  });
});
