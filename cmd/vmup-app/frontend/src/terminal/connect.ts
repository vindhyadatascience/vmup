import { Events } from "@wailsio/runtime";
import { App } from "../service";
import type { Renderer } from "./renderer";

/** How much output is shown before the service hears of it. */
const ACK_BYTES = 64 << 10;
const ACK_DELAY = 250;

function decode(base64: string | null): Uint8Array {
  return Uint8Array.from(atob(base64 ?? ""), (c) => c.charCodeAt(0));
}

/** The calls about each terminal, which have to arrive in order. */
const calls = new Map<number, Promise<unknown>>();

function inOrder<T>(id: number, call: () => Promise<T>): Promise<T> {
  const next = (calls.get(id) ?? Promise.resolve()).then(call, call);
  calls.set(id, next);
  const forget = () => calls.get(id) === next && calls.delete(id);
  next.then(forget, forget);
  return next;
}

/**
 * Connects a terminal of the service to what draws it, beginning with its recent
 * output. The offsets of the output tell what has been shown already and whether
 * something is missing, in which case it begins again.
 */
export function connect(id: number, screen: Renderer, onError: (e: unknown) => void) {
  let closed = false;
  let attaching = false;
  let waiting: { offset: number; data: Uint8Array }[] = []; // came in while attaching
  let next = 0; // the offset of what comes next
  let shown = 0; // the offset up to which it has been processed
  let acked = 0;
  let quiet = true; // the terminal is not to answer what it is shown
  let fitting = false; // the service is to know of a new size
  let timer: ReturnType<typeof setTimeout> | undefined;

  const ack = () => {
    clearTimeout(timer);
    timer = undefined;
    if (closed || shown === acked) return;
    acked = shown;
    void inOrder(id, () => App.AckTerminal(id, acked)).catch(console.error);
  };

  const write = (data: Uint8Array) => {
    next += data.length;
    const end = next;
    screen.write(data, () => {
      shown = end;
      if (shown - acked >= ACK_BYTES) ack();
      else timer ??= setTimeout(ack, ACK_DELAY);
    });
  };

  const output = (offset: number, data: Uint8Array) => {
    if (offset > next) void attach();
    else if (offset + data.length > next) write(data.subarray(next - offset));
  };

  const fit = () => {
    if (closed || attaching) return;
    fitting = true;
    screen.fit();
    fitting = false;
  };

  const attach = async () => {
    attaching = true;
    try {
      const replay = await inOrder(id, () => App.AttachTerminal(id));
      if (closed) return;
      const data = decode(replay.data);
      // What has been shown before may contain questions to the terminal that it
      // has answered; the program would take another answer for typing.
      const seen = Math.min(Math.max(replay.seen - replay.offset, 0), data.length);
      quiet = true;
      screen.reset();
      screen.resize(replay.cols, replay.rows); // for which it was written
      screen.write(decode(replay.restore));
      next = acked = replay.offset;
      write(data.subarray(0, seen));
      await new Promise<void>((done) => screen.write(new Uint8Array(), done));
      quiet = false;
      write(data.subarray(seen));
      await new Promise<void>((done) => screen.write(new Uint8Array(), done));
    } catch (e) {
      if (!closed) onError(e);
      return; // leaves attaching set, since there is nothing to show
    }
    if (closed) return;
    attaching = false;
    fit();
    const missed = waiting;
    waiting = [];
    for (const { offset, data } of missed) {
      if (attaching) waiting.push({ offset, data });
      else output(offset, data);
    }
  };

  const off = Events.On("term", (e) => {
    if (e.data.id !== id) return;
    const data = decode(e.data.data);
    if (attaching) waiting.push({ offset: e.data.offset, data });
    else output(e.data.offset, data);
  });

  // One call at a time, or they could overtake each other.
  let typed = "";
  let sending = false;
  const send = async () => {
    if (sending) return;
    sending = true;
    while (typed) {
      const text = typed;
      typed = "";
      await App.TypeInTerminal(id, text).catch(() => {}); // it has ended, as the page says
    }
    sending = false;
  };
  screen.onData((text) => {
    if (closed || quiet) return;
    typed += text;
    void send();
  });
  screen.onResize((cols, rows) => {
    if (fitting) void inOrder(id, () => App.ResizeTerminal(id, cols, rows)).catch(console.error);
  });

  void attach();
  return {
    fit,
    close() {
      closed = true;
      clearTimeout(timer);
      off();
      void inOrder(id, () => App.DetachTerminal(id, shown)).catch(console.error);
    },
  };
}
