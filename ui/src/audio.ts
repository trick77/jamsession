// The largest file the server takes for a tune.
export const MAX_TUNE_BYTES = 100 * 1024 * 1024;

// Not every system tells the browser what a file is; then its name does.
const TYPES: Record<string, string> = {
  aac: "audio/aac",
  aif: "audio/aiff",
  aiff: "audio/aiff",
  flac: "audio/flac",
  m4a: "audio/mp4",
  mp3: "audio/mpeg",
  mp4: "audio/mp4",
  oga: "audio/ogg",
  ogg: "audio/ogg",
  opus: "audio/ogg",
  wav: "audio/wav",
  webm: "audio/webm",
  wma: "audio/x-ms-wma",
};

// The file's audio type; empty when it is not audio.
export function audioType(file: File): string {
  if (file.type.startsWith("audio/")) return file.type;
  // A type that says something else counts, except the one for "some bytes".
  if (file.type && file.type !== "application/octet-stream") return "";
  const ending = /\.([^.]+)$/.exec(file.name)?.[1].toLowerCase() ?? "";
  return TYPES[ending] ?? "";
}
