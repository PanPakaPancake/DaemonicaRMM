// Typisierter Client für die REST-API /api/v1.
// Die Typen in schema.gen.ts werden aus api/openapi.yaml erzeugt
// (`npm run api:generate`) und nie von Hand geändert.
import createClient from "openapi-fetch";

import type { components, paths } from "./schema.gen";

export type Problem = components["schemas"]["Problem"];

/** Basis-Pfad der API; gleiche Origin wie die Web-Oberfläche. */
export const API_BASE_URL = "/api/v1";

export function createApiClient(
  options: { fetch?: typeof globalThis.fetch } = {},
) {
  return createClient<paths>({
    // Absolute URL derselben Origin (fetch/Request brauchen eine absolute URL).
    baseUrl: new URL(API_BASE_URL, window.location.origin).href,
    // Cookies nur an die eigene Origin; keine Anfragen an fremde Server.
    credentials: "same-origin",
    ...(options.fetch ? { fetch: options.fetch } : {}),
  });
}

/** Prüft, ob eine Fehlerantwort dem Problem-Format (RFC 9457) entspricht. */
export function isProblem(value: unknown): value is Problem {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v.type === "string" &&
    typeof v.title === "string" &&
    typeof v.status === "number"
  );
}
