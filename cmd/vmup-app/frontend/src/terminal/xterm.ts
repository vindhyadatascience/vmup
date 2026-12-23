import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { UnicodeGraphemesAddon } from "@xterm/addon-unicode-graphemes";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { WebglAddon } from "@xterm/addon-webgl";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { copy, pasted } from "../clipboard";
import { isMac, type Renderer, type RendererOptions } from "./renderer";
import { themes } from "./theme";

const dark = matchMedia("(prefers-color-scheme: dark)");
const theme = () => (dark.matches ? themes.dark : themes.light);

export class XtermRenderer implements Renderer {
  private term: Terminal;
  private fitter = new FitAddon();
  private search = new SearchAddon();
  private box?: HTMLElement;
  private recolour = () => {
    this.term.options.theme = theme();
  };

  constructor(private options: RendererOptions) {
    const activate = (e: MouseEvent, url: string) => {
      if (isMac ? e.metaKey : e.ctrlKey) options.onLink(url);
    };
    this.term = new Terminal({
      allowProposedApi: true, // for the Unicode version
      cursorBlink: true,
      fontFamily: 'Menlo, Consolas, "DejaVu Sans Mono", "Liberation Mono", monospace',
      fontSize: 13,
      linkHandler: { activate },
      minimumContrastRatio: 4.5,
      scrollback: 10000,
      theme: theme(),
    });
    this.term.loadAddon(this.fitter);
    this.term.loadAddon(this.search);
    this.term.loadAddon(new WebLinksAddon(activate));
    this.term.loadAddon(new UnicodeGraphemesAddon()); // and makes it the active version
    this.term.attachCustomKeyEventHandler((e) => this.key(e));
    dark.addEventListener("change", this.recolour);
  }

  /** Handles the app's own keys. True leaves the key to the terminal. */
  private key(e: KeyboardEvent): boolean {
    // Elsewhere Ctrl alone belongs to the programs in the terminal.
    const mine = isMac ? e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey : e.ctrlKey && e.shiftKey && !e.altKey;
    if (!mine) return true;
    const act = {
      KeyC: () => this.term.hasSelection() && void copy(this.term.getSelection()).catch(console.error),
      KeyF: () => this.options.onFind(),
      // On a Mac the system pastes.
      KeyV: isMac ? undefined : () => void pasted().then((text) => this.term.paste(text), console.error),
    }[e.code];
    if (!act) return true;
    e.preventDefault();
    if (e.type === "keydown") act();
    return false;
  }

  open(box: HTMLElement) {
    this.box = box;
    this.term.open(box);
    try {
      const webgl = new WebglAddon();
      webgl.onContextLoss(() => webgl.dispose()); // the DOM takes over
      this.term.loadAddon(webgl);
    } catch (e) {
      console.warn("Terminals are drawn without WebGL:", e);
    }
  }

  write(data: Uint8Array, done?: () => void) {
    this.term.write(data, done);
  }

  onData(callback: (text: string) => void) {
    this.term.onData(callback);
  }

  onResize(callback: (cols: number, rows: number) => void) {
    this.term.onResize(({ cols, rows }) => callback(cols, rows));
  }

  resize(cols: number, rows: number) {
    this.term.resize(cols, rows);
  }

  fit() {
    // Not while there is hardly any room, as in the middle of a layout change.
    if (this.box && this.box.clientWidth > 40 && this.box.clientHeight > 20) this.fitter.fit();
  }

  reset() {
    this.term.reset();
  }

  focus() {
    this.term.focus();
  }

  find(text: string, back = false) {
    return back ? this.search.findPrevious(text) : this.search.findNext(text);
  }

  dispose() {
    dark.removeEventListener("change", this.recolour);
    this.term.dispose();
  }
}
