import "@rilldata/web-common/app.css";
import { mount } from "svelte";
import VbiPreviewApp from "./VbiPreviewApp.svelte";

const target = document.getElementById("app");
if (!target) {
  throw new Error("Missing #app mount container for VBI preview.");
}

mount(VbiPreviewApp, { target });
