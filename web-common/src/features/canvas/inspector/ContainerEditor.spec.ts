import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { tick } from "svelte";
import { writable } from "svelte/store";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parseDocument } from "yaml";
import type { FileArtifact } from "../../entity-management/file-artifact";
import type { CanvasEntity } from "../stores/canvas-entity";
import type { RowsBlock } from "../stores/layout-blocks";
import ContainerEditor from "./ContainerEditor.svelte";

const YAML = `type: canvas
rows:
  - name: story
    rows: []
`;

afterEach(cleanup);

function setup(yaml = YAML) {
  const updateEditorContent = vi.fn();
  const fileArtifact = {
    editorContent: writable(yaml),
    updateEditorContent,
    saveLocalContent: vi.fn(() => Promise.resolve()),
  } as unknown as FileArtifact;
  const canvas = {
    parsedContent: writable(parseDocument(yaml)),
    hiddenPaths: writable(new Set<string>()),
    fileArtifact,
    setSelectedBlock: vi.fn(),
    renameBlockKey: vi.fn(),
  } as unknown as CanvasEntity;
  const props = (name: string) => ({
    container: { name } as RowsBlock,
    blockIndex: 0,
    canvas,
    fileArtifact,
    autoSave: true,
  });
  const view = render(ContainerEditor, props("story"));
  const input = screen.getByLabelText("Container name") as HTMLInputElement;
  // The container as the editor wrote it last.
  const written = () => {
    const canvas = parseDocument(
      updateEditorContent.mock.lastCall?.[0] as string,
    ).toJSON() as { rows: Record<string, unknown>[] };
    return canvas.rows[0];
  };
  return { view, input, props, written, updateEditorContent };
}

describe("ContainerEditor", () => {
  it("keeps a name being typed when the layout hands it a new block with the same name", async () => {
    const { view, input, props } = setup();
    await fireEvent.input(input, { target: { value: "revenue_story" } });

    // A reconcile of an unrelated edit rebuilds the layout's block objects.
    await view.rerender(props("story"));
    await tick();
    expect(input.value).toBe("revenue_story");

    // A rename of the block still resets the draft.
    await view.rerender(props("story_2"));
    await tick();
    expect(input.value).toBe("story_2");
  });

  it("turns the frame viewers see around the container on and off in the YAML", async () => {
    const off = setup();
    const frame = () => screen.getByRole("switch", { name: /frame/i });
    expect(frame()).toHaveAttribute("aria-checked", "false");
    await fireEvent.click(frame());
    // The frame goes before the container's rows.
    expect(Object.entries(off.written())).toEqual([
      ["name", "story"],
      ["frame", true],
      ["rows", []],
    ]);
    cleanup();

    const on = setup(YAML.replace("rows: []", "frame: true\n    rows: []"));
    expect(frame()).toHaveAttribute("aria-checked", "true");
    await fireEvent.click(frame());
    expect(on.written()).toEqual({ name: "story", rows: [] });
  });

  it("asks before ungrouping a container whose viewer controls would go with it", async () => {
    const { written, updateEditorContent } = setup(`type: canvas
rows:
  - name: story
    controls:
      - filter: publisher
      - time: grain
        options: [day, week]
    rows:
      - items:
          - name: kpis
            ignore_controls: [publisher]
            kpi_grid: { metrics_view: bids, measures: [total_bids] }
`);
    await fireEvent.click(screen.getByRole("button", { name: "Ungroup" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("Its 2 viewer controls will be removed");
    expect(updateEditorContent).not.toHaveBeenCalled();

    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Ungroup" }),
    );
    await waitFor(() => expect(updateEditorContent).toHaveBeenCalled());
    // The widget's row takes the container's place, and opts out of nothing that is gone.
    expect(written()).toEqual({
      items: [
        {
          name: "kpis",
          kpi_grid: { metrics_view: "bids", measures: ["total_bids"] },
        },
      ],
    });
  });

  it("ungroups a container without viewer controls at once", async () => {
    const { updateEditorContent } = setup();
    await fireEvent.click(screen.getByRole("button", { name: "Ungroup" }));
    await waitFor(() => expect(updateEditorContent).toHaveBeenCalled());
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
});
