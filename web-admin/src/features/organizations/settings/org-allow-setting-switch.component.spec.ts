// @vitest-environment jsdom
import { httpClient } from "@rilldata/web-admin/client/http-client";
import { QueryClient } from "@tanstack/svelte-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import OrgAllowSettingSwitch from "./OrgAllowSettingSwitch.svelte";

vi.mock("@rilldata/web-admin/client/http-client", () => ({
  httpClient: vi.fn(),
}));

const ORG = "acme";
const request = vi.mocked(httpClient);

function respondWithOrg(organization: Record<string, unknown>) {
  request.mockImplementation((() =>
    Promise.resolve({
      organization: { name: ORG, ...organization },
    })) as typeof httpClient);
}

function renderSwitch(
  setting: "disableProjectDomainAccess" | "disablePublicUrls",
) {
  render(OrgAllowSettingSwitch, {
    props: {
      organization: ORG,
      setting,
      title: "Title",
      description: "Description",
      learnMoreHref: "https://docs.rilldata.com",
    },
    context: new Map<string | symbol, unknown>([
      [
        "$$_queryClient",
        new QueryClient({ defaultOptions: { queries: { retry: false } } }),
      ],
    ]),
  });
}

beforeEach(() => {
  request.mockReset();
  respondWithOrg({});
});
afterEach(() => {
  cleanup();
});

describe("OrgAllowSettingSwitch", () => {
  it.each(["disableProjectDomainAccess", "disablePublicUrls"] as const)(
    "saves %s when the switch is toggled with the keyboard",
    async (setting) => {
      renderSwitch(setting);

      // The switch is disabled until the org has loaded.
      const toggle = screen.getByRole("switch");
      await waitFor(() => expect(toggle.hasAttribute("disabled")).toBe(false));
      expect(toggle.getAttribute("aria-checked")).toBe("true");
      // Bits UI toggles on Space without a click event.
      await fireEvent.keyDown(toggle, { key: " " });

      await waitFor(() =>
        expect(request).toHaveBeenCalledWith(
          expect.objectContaining({
            method: "PATCH",
            url: `/v1/orgs/${ORG}`,
            data: { [setting]: true },
          }),
        ),
      );
    },
  );

  it("shows the switch off when the org has the setting turned off", async () => {
    respondWithOrg({ disablePublicUrls: true });
    renderSwitch("disablePublicUrls");

    const toggle = screen.getByRole("switch");
    await waitFor(() => expect(toggle.hasAttribute("disabled")).toBe(false));
    expect(toggle.getAttribute("aria-checked")).toBe("false");
  });
});
