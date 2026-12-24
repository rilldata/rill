import { ExportResponse } from "@rilldata/web-common/proto/gen/rill/runtime/v1/queries_pb";
import type { V1Query } from "@rilldata/web-common/runtime-client";
import { RUNTIME_CONTEXT_KEY } from "@rilldata/web-common/runtime-client/v2/context";
import { QueryClient } from "@tanstack/svelte-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ExportMenu from "./ExportMenu.svelte";

const downloadUrlPath = "/v1/download?token=t";
const downloadUrl = `http://runtime.test${downloadUrlPath}`;

describe("ExportMenu", () => {
  let respond: (response: Response) => void;

  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise<Response>((resolve) => (respond = resolve))),
    );
    vi.stubGlobal("open", vi.fn());
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  // Renders the menu, exports as CSV and returns the trigger.
  async function exportCSV(props: { workspace?: boolean; query: V1Query }) {
    render(ExportMenu, {
      props: {
        label: "Export data",
        workspace: props.workspace,
        getQuery: () => props.query,
      },
      context: new Map<unknown, unknown>([
        ["$$_queryClient", new QueryClient()],
        [
          RUNTIME_CONTEXT_KEY,
          {
            host: "http://runtime.test",
            instanceId: "default",
            queryService: {
              export: () =>
                Promise.resolve(new ExportResponse({ downloadUrlPath })),
            },
          },
        ],
      ]),
    });
    const trigger = screen.getByLabelText("Export data");
    await fireEvent.keyDown(trigger, { key: "Enter" });
    await fireEvent.click(
      await screen.findByRole("menuitem", { name: "Export as CSV" }),
    );
    return trigger;
  }

  it("leaves a model export to the browser's native download", async () => {
    const trigger = await exportCSV({
      workspace: true,
      query: { tableRowsRequest: { tableName: "orders" } },
    });

    await waitFor(() =>
      expect(window.open).toHaveBeenCalledWith(downloadUrl, "_self"),
    );
    expect(fetch).not.toHaveBeenCalled();
    expect(trigger).toBeEnabled();
  });

  it("fetches a dashboard export and blocks another one until it settles", async () => {
    const trigger = await exportCSV({
      query: { metricsViewRowsRequest: { metricsViewName: "orders" } },
    });

    await waitFor(() => expect(fetch).toHaveBeenCalledWith(downloadUrl));
    expect(window.open).not.toHaveBeenCalled();
    expect(trigger).toBeDisabled();

    respond(new Response("query failed", { status: 500 }));
    await waitFor(() => expect(trigger).toBeEnabled());
  });
});
