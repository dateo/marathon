// Files in a chat message (a photo, a PDF, a log): the web UI uploads each one
// at once (POST /api/chat/upload), the agent's relay saves it under
// ~/chat-uploads/<session>/ and answers its path, and the message names the
// paths so Claude reads the files with its Read tool, pictures included.

export const UPLOAD_MAX = 20 * 1024 * 1024;
export const UPLOAD_MAX_WORDS = "20 MB";
export const MAX_FILES = 10;

// fileToBase64: a File's content as base64 (without the data: prefix).
export function fileToBase64(file) {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(new Error(`Could not read ${file.name}.`));
    r.readAsDataURL(file);
  });
}

// composeMessage: the text, then one "Attached: <path>" line per file.
export function composeMessage(text, files) {
  const lines = (files || []).filter((f) => f.path).map((f) => `Attached: ${f.path}`);
  const body = String(text || "").trim();
  if (!lines.length) return body;
  return body ? `${body}\n\n${lines.join("\n")}` : lines.join("\n");
}

// splitAttached: a sent message's text and the files it names, for showing
// the files as chips instead of path lines.
export function splitAttached(message) {
  const files = [];
  const kept = [];
  for (const line of String(message || "").split("\n")) {
    const m = /^Attached: (\/\S.*)$/.exec(line);
    if (m) files.push({ path: m[1], name: m[1].split("/").pop() }); else kept.push(line);
  }
  return { text: kept.join("\n").trim(), files };
}

export const isImage = (f) => /^image\/(png|jpe?g|gif|webp|heic|heif|avif)$/i.test(f?.type || "")
  || /\.(png|jpe?g|gif|webp|heic|heif|avif)$/i.test(f?.name || "");

// filesFrom: the files of a drop or a paste (DataTransfer), skipping folders
// and plain text.
export function filesFrom(dt) {
  if (!dt) return [];
  if (dt.items?.length) {
    return [...dt.items].filter((i) => i.kind === "file").map((i) => i.getAsFile()).filter(Boolean);
  }
  return [...(dt.files || [])];
}

export const hasFiles = (dt) => !!dt && [...(dt.types || [])].includes("Files");
