import type { Interceptor } from "@connectrpc/connect";

/**
 * RuntimeService RPCs whose requests take a `locale`,
 * which the runtime uses to localize display names and descriptions with the project's translations (`locales/<locale>.json`).
 */
const LOCALIZED_RUNTIME_METHODS = new Set([
  "ListResources",
  "GetResource",
  "GetExplore",
]);

/**
 * Sets the `locale` of localized runtime requests to the user's locale, unless the caller set it explicitly.
 * Doing it in the transport covers every call site, and the locale doesn't need to be part of query keys
 * because changing the locale reloads the page (Paraglide's `setLocale`).
 */
export function createLocaleInterceptor(getLocale: () => string): Interceptor {
  return (next) => (req) => {
    if (
      req.service.typeName === "rill.runtime.v1.RuntimeService" &&
      LOCALIZED_RUNTIME_METHODS.has(req.method.name)
    ) {
      const message = req.message as { locale?: string };
      if (!message.locale) message.locale = getLocale();
    }
    return next(req);
  };
}
