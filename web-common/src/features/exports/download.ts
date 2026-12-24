import { downloadBlob } from "./xlsx/client";

// Downloads an export from the runtime's /v1/download endpoint.
// It fetches the file instead of navigating to the URL: a failed export answers with a
// plain-text error page, which would replace the dashboard (or show "refused to connect"
// inside an embed's iframe) without ever telling the user what went wrong.
// The page holds the whole file until it's saved, so only use this for exports with a size limit.
export async function downloadExport(url: string): Promise<void> {
  // Leaving the page cancels the fetch, so have the browser ask first.
  const confirmLeave = (event: BeforeUnloadEvent) => event.preventDefault();
  window.addEventListener("beforeunload", confirmLeave);
  try {
    const response = await fetch(url);
    if (!response.ok) {
      throw new Error(await downloadErrorMessage(response));
    }
    const blob = await response.blob();
    downloadBlob(blob, exportFilename(response));
  } finally {
    window.removeEventListener("beforeunload", confirmLeave);
  }
}

async function downloadErrorMessage(response: Response): Promise<string> {
  // The runtime writes its errors as plain text; other bodies come from a proxy in front of it.
  if (response.headers.get("Content-Type")?.startsWith("text/plain")) {
    const message = (await response.text()).trim();
    if (message) return message;
  }
  return `${response.status} ${response.statusText}`.trim();
}

const extensionByContentType: Record<string, string> = {
  "text/csv": "csv",
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "xlsx",
  "application/octet-stream": "parquet",
};

// Takes the filename the runtime chose, which is percent-encoded in filename* when it isn't ASCII.
// Runtimes that predate exposing Content-Disposition to cross-origin callers fall back to a name by content type.
function exportFilename(response: Response): string {
  const disposition = response.headers.get("Content-Disposition") ?? "";
  const encoded = /filename\*=utf-8''([^;]+)/i.exec(disposition);
  if (encoded) return decodeURIComponent(encoded[1]);
  const plain = /filename=(?:"([^"]+)"|([^;]+))/.exec(disposition);
  if (plain) return plain[1] ?? plain[2];
  const contentType = response.headers.get("Content-Type")?.split(";")[0];
  const extension = extensionByContentType[contentType ?? ""];
  return extension ? `export.${extension}` : "export";
}
