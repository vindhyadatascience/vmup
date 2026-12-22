import { Clipboard } from "@wailsio/runtime";

// Only the test build runs in a browser, whose page comes from a web server. It
// has no native clipboard or dialogs.
export const inBrowser = /^https?:$/.test(location.protocol) && !location.hostname.startsWith("wails");

export const copy = (text: string) => (inBrowser ? navigator.clipboard.writeText(text) : Clipboard.SetText(text));
export const pasted = () => (inBrowser ? navigator.clipboard.readText() : Clipboard.Text());
