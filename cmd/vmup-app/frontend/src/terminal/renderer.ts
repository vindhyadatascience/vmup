/**
 * What draws a terminal. The rest of the app knows only this, so that another
 * emulator can take xterm.js's place: write its adapter and change
 * createRenderer.
 */
export interface Renderer {
  open(box: HTMLElement): void;
  /** Shows output. done is called once it has been processed, in order. */
  write(data: Uint8Array, done?: () => void): void;
  /** Calls back with what the user types and what the terminal answers. */
  onData(callback: (text: string) => void): void;
  onResize(callback: (cols: number, rows: number) => void): void;
  resize(cols: number, rows: number): void;
  /** Resizes the terminal to fill its box. */
  fit(): void;
  /** Goes back to an empty terminal. */
  reset(): void;
  focus(): void;
  /** Selects the next match, or the previous one, and says if there is any. */
  find(text: string, back?: boolean): boolean;
  dispose(): void;
}

export interface RendererOptions {
  /** A link was clicked with the modifier key held. */
  onLink(url: string): void;
  /** The key for finding text was pressed. */
  onFind(): void;
}

export const isMac = navigator.userAgent.includes("Macintosh");

/** The emulator is loaded when the first terminal is opened. */
export async function createRenderer(options: RendererOptions): Promise<Renderer> {
  const { XtermRenderer } = await import("./xterm");
  return new XtermRenderer(options);
}
