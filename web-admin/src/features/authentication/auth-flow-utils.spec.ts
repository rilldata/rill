import { describe, expect, it } from "vitest";
import {
  buildDeviceConfirmationURL,
  getSafeRedirectURL,
  isHTTPURL,
  isValidUserCode,
} from "./auth-flow-utils";

describe("isValidUserCode", () => {
  it("accepts codes in the format the admin service issues", () => {
    expect(isValidUserCode("AB12-CD34")).toBe(true);
  });

  it("rejects anything else", () => {
    for (const code of [
      null,
      "",
      "AB12CD34",
      "ab12-cd34",
      "AB12-CD34&code_confirmed=true",
      "AB12-CD345",
    ]) {
      expect(isValidUserCode(code)).toBe(false);
    }
  });
});

describe("buildDeviceConfirmationURL", () => {
  it("keeps a crafted user code as a single value", () => {
    const url = new URL(
      buildDeviceConfirmationURL(
        "https://admin.example.com",
        "AB12-CD34&code_confirmed=true",
        false,
      ),
    );
    expect(url.pathname).toBe("/auth/oauth/device");
    expect(url.searchParams.getAll("user_code")).toEqual([
      "AB12-CD34&code_confirmed=true",
    ]);
    expect(url.searchParams.getAll("code_confirmed")).toEqual(["false"]);
  });

  it("supports an admin URL with a path", () => {
    expect(
      buildDeviceConfirmationURL("https://example.com/api", "AB12-CD34", true),
    ).toBe(
      "https://example.com/api/auth/oauth/device?user_code=AB12-CD34&code_confirmed=true",
    );
  });
});

describe("getSafeRedirectURL", () => {
  const allowed = ["https://ui.example.com", "https://admin.example.com/api"];

  it("allows the current and admin origins", () => {
    expect(
      getSafeRedirectURL("https://ui.example.com/-/auth/cli/success", allowed),
    ).toBe("https://ui.example.com/-/auth/cli/success");
    expect(
      getSafeRedirectURL(
        "https://admin.example.com/github/post-auth-redirect?x=1",
        allowed,
      ),
    ).toBe("https://admin.example.com/github/post-auth-redirect?x=1");
  });

  it("resolves relative paths against the current origin", () => {
    expect(getSafeRedirectURL("/-/auth/cli/success", allowed)).toBe(
      "https://ui.example.com/-/auth/cli/success",
    );
  });

  it("rejects script URLs and other sites", () => {
    for (const redirect of [
      null,
      "",
      "javascript:alert(document.domain)",
      "JaVaScRiPt:alert(1)",
      "data:text/html,<script>alert(1)</script>",
      "https://evil.example.com/",
      "//evil.example.com/",
      "/\\evil.example.com/",
      "https://ui.example.com.evil.example.com/",
      "https://ui.example.com@evil.example.com/",
    ]) {
      expect(getSafeRedirectURL(redirect, allowed)).toBeUndefined();
    }
  });
});

describe("isHTTPURL", () => {
  it("only accepts absolute http(s) URLs", () => {
    expect(isHTTPURL("https://client.example.com/cb?code=1")).toBe(true);
    expect(isHTTPURL("http://localhost:3000/callback")).toBe(true);
    expect(isHTTPURL("javascript:alert(1)")).toBe(false);
    expect(isHTTPURL("/relative")).toBe(false);
    expect(isHTTPURL(undefined)).toBe(false);
  });
});
