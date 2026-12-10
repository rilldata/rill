/**
 * Device user codes are 8 base-36 characters, shown as two groups of four (see generateUserCode in admin/auth_code.go).
 */
const USER_CODE_PATTERN = /^[0-9A-Z]{4}-[0-9A-Z]{4}$/;

export function isValidUserCode(code: string | null): code is string {
  return !!code && USER_CODE_PATTERN.test(code);
}

/**
 * Builds the admin request that confirms or rejects a device user code.
 * The query is built with URLSearchParams so a crafted user code can not add its own parameters.
 */
export function buildDeviceConfirmationURL(
  adminURL: string,
  userCode: string,
  confirmed: boolean,
): string {
  const params = new URLSearchParams({
    user_code: userCode,
    code_confirmed: String(confirmed),
  });
  return `${adminURL}/auth/oauth/device?${params.toString()}`;
}

/**
 * Returns the redirect as an absolute URL if it is safe to send the browser there after an auth flow, otherwise undefined.
 * Only http(s) URLs on one of the given origins are allowed,
 * so a crafted link can neither run script (javascript: URLs) nor send the user to another site.
 */
export function getSafeRedirectURL(
  redirect: string | null,
  allowedOrigins: string[],
): string | undefined {
  if (!redirect || allowedOrigins.length === 0) return undefined;

  let url: URL;
  try {
    // Relative paths resolve against the first allowed origin, which should be the current page's.
    url = new URL(redirect, allowedOrigins[0]);
  } catch {
    return undefined;
  }

  if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
  const origins = allowedOrigins.map((origin) => new URL(origin).origin);
  if (!origins.includes(url.origin)) return undefined;
  return url.toString();
}

/**
 * Returns true if the value is an absolute http(s) URL.
 */
export function isHTTPURL(value: unknown): value is string {
  if (typeof value !== "string") return false;
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:";
  } catch {
    return false;
  }
}
