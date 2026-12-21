// What of Mayka's reply is said aloud on a call, and when. Her reply is
// written for the ear already (the coordinator tells her it will be heard),
// so this only takes out what a voice would stumble on and cuts the reply
// into sentences as it grows, so she starts talking before she has finished
// writing.

/** A reply's text as a voice should say it: no marks, no code, no addresses. */
export function speakable(text: string): string {
  return text
    .replace(/```[\s\S]*?(```|$)/g, " ")
    .replace(/!\[[^\]]*\]\([^)]*\)/g, " ")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/https?:\/\/\S+/g, "a link")
    .replace(/^\s{0,3}(#{1,6}|>|[-*+]|\d+[.)])\s+/gm, "")
    .replace(/^\s*\|?[\s:|-]+\|[\s:|-]*$/gm, " ")
    .replace(/\|/g, ", ")
    .replace(/[*_`~]+/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

// A sentence ends at its closing mark followed by space, or at a line's end.
const SENTENCE_END = /[.!?:…]["')\]]*\s+|\n+/g;

/** A sentence longer than this is said in parts. */
const LONG = 150;
/** No part is shorter than this, so a list of short items stays whole. */
const SHORT = 50;

/**
 * A long sentence in parts, cut at its commas. A voice that records a whole
 * sentence before saying it keeps the listener waiting for a long one; the
 * parts are recorded one after another, so she starts sooner.
 */
export function clauses(sentence: string): string[] {
  if (sentence.length <= LONG) return [sentence];
  const parts: string[] = [];
  let part = "";
  for (const piece of sentence.split(/(?<=[,;])\s+/)) {
    part = part ? `${part} ${piece}` : piece;
    if (part.length >= SHORT) {
      parts.push(part);
      part = "";
    }
  }
  if (part) {
    if (parts.length) parts[parts.length - 1] += ` ${part}`;
    else parts.push(part);
  }
  return parts;
}

/**
 * Follows one reply as it is written and gives back each sentence once it is
 * whole. The reply arrives as snapshots of all of it so far; when she stops
 * to work and writes again, the snapshot starts over, and so does this.
 */
export class Reader {
  private said = "";

  /** The sentences to say now. `done` hands over the unfinished rest too. */
  next(text: string, done: boolean): string[] {
    // A snapshot cut short ends in an ellipsis that is not hers.
    if (!done && text.endsWith("…")) text = text.slice(0, -1);
    let from = this.said.length;
    if (!text.startsWith(this.said)) {
      // The finished reply can differ from what was shown of it; carry on
      // after the last words said if they are in it, or start over.
      const tail = this.said.slice(-48);
      const at = tail ? text.lastIndexOf(tail) : -1;
      from = at >= 0 ? at + tail.length : 0;
    }
    const rest = text.slice(from);
    let end = 0;
    if (done) {
      end = rest.length;
    } else {
      SENTENCE_END.lastIndex = 0;
      while (SENTENCE_END.exec(rest)) end = SENTENCE_END.lastIndex;
    }
    this.said = text.slice(0, from + end);
    if (!end) return [];
    const whole = rest.slice(0, end);
    const sentences: string[] = [];
    let start = 0;
    SENTENCE_END.lastIndex = 0;
    while (SENTENCE_END.exec(whole)) {
      sentences.push(whole.slice(start, SENTENCE_END.lastIndex));
      start = SENTENCE_END.lastIndex;
    }
    if (start < whole.length) sentences.push(whole.slice(start));
    return sentences.map(speakable).filter(Boolean).flatMap(clauses);
  }

  /** Forgets the reply, for the next one. */
  reset(): void {
    this.said = "";
  }
}

const words = (text: string): string[] =>
  text
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s']/gu, " ")
    .split(/\s+/)
    .filter(Boolean);

/**
 * Whether what was heard is her own voice coming back through the
 * microphone: the same words, in the same order, as something she just said.
 * The phone takes most of her voice out of what it hears, not all of it. A
 * word at either end may be cut in half, so those may differ.
 */
export function echoes(heard: string, said: string[]): boolean {
  const mine = ` ${words(said.join(" ")).join(" ")} `;
  const theirs = words(heard);
  if (!theirs.length || mine.length < 3) return false;
  const within = (part: string[]) => part.length > 0 && mine.includes(` ${part.join(" ")} `);
  if (within(theirs)) return true;
  return theirs.length >= 3 && (within(theirs.slice(1)) || within(theirs.slice(0, -1)));
}
