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

/** Her first words are said on their own when they end within this. */
const OPENING = 60;
const OPENING_END = /[,;]\s+/g;

/**
 * Where a reply's first words end, when it opens with a short clause
 * ("Great, ...", "Okay, I'm on it; ..."): 0 when it does not. A voice needs
 * time to record what it says, more the longer it is, so the wait before
 * she is heard at all is shortest when the first thing recorded is short.
 */
function opening(text: string): number {
  OPENING_END.lastIndex = 0;
  const found = OPENING_END.exec(text);
  if (!found || OPENING_END.lastIndex > OPENING) return 0;
  // Not when the sentence is over that soon anyway.
  SENTENCE_END.lastIndex = 0;
  const sentence = SENTENCE_END.exec(text);
  if (sentence && SENTENCE_END.lastIndex <= OPENING) return 0;
  return OPENING_END.lastIndex;
}

/**
 * Follows one reply as it is written and gives back each sentence once it is
 * whole. The reply arrives as snapshots of all of it so far; when she stops
 * to work and writes again, the snapshot starts over, and so does this.
 */
export class Reader {
  private said = "";
  /** The reply as last seen, and the last words said in this turn. */
  private last = "";
  private tail = "";

  /** The sentences to say now. `done` hands over the unfinished rest too. */
  next(text: string, done: boolean): string[] {
    // A snapshot cut short ends in an ellipsis that is not hers.
    if (!done && text.endsWith("…")) text = text.slice(0, -1);
    const out: string[] = [];
    let from = this.said.length;
    if (done ? !text.startsWith(this.said) : !text.startsWith(this.last)) {
      // She stopped to work and writes again, or the finished reply differs
      // from what was shown of it. What was left of the earlier stretch is
      // said first; the new text carries on after the last words said if
      // they are in it, or starts over.
      if (!done) out.push(this.last.slice(this.said.length));
      const at = this.tail ? text.lastIndexOf(this.tail) : -1;
      from = at >= 0 ? at + this.tail.length : 0;
    }
    const rest = text.slice(from);
    let end = 0;
    if (done) {
      end = rest.length;
    } else {
      SENTENCE_END.lastIndex = 0;
      while (SENTENCE_END.exec(rest)) end = SENTENCE_END.lastIndex;
    }
    // At the start of a reply her first words go ahead of their sentence.
    const first = from === 0 && this.said === "" ? opening(rest) : 0;
    if (first > end) end = first;
    this.last = text;
    this.keep(text.slice(0, from + end));
    const whole = rest.slice(0, end);
    let start = 0;
    if (first) {
      out.push(whole.slice(0, first));
      start = first;
    }
    SENTENCE_END.lastIndex = 0;
    while (SENTENCE_END.exec(whole)) {
      if (SENTENCE_END.lastIndex <= start) continue;
      out.push(whole.slice(start, SENTENCE_END.lastIndex));
      start = SENTENCE_END.lastIndex;
    }
    if (start < whole.length) out.push(whole.slice(start));
    return out.map(speakable).filter(Boolean).flatMap(clauses);
  }

  /**
   * What she has written and not said, once she has stopped writing for a
   * moment: the last sentence before she turns to work has nothing after it
   * to show it is whole, and would otherwise wait in silence.
   */
  settled(): string[] {
    const rest = this.last.slice(this.said.length);
    if (!/[.!?…]["')\]]*\s*$/.test(rest)) return [];
    this.keep(this.last);
    return [rest].map(speakable).filter(Boolean).flatMap(clauses);
  }

  private keep(said: string): void {
    this.said = said;
    if (said.trim()) this.tail = said.slice(-48);
  }

  /** Forgets the reply, for the next one. */
  reset(): void {
    this.said = "";
    this.last = "";
    this.tail = "";
  }
}

const words = (text: string): string[] =>
  text
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s']/gu, " ")
    .split(/\s+/)
    // "names" heard for her "name's" is still her word.
    .map((word) => (word.length > 3 ? word.replace(/'s$|s$/, "") : word))
    .filter(Boolean);

/**
 * Whether what was heard is her own voice coming back through the
 * microphone: the same words, in the same order, as something she just said.
 * The phone takes most of her voice out of what it hears, not all of it.
 *
 * While she speaks any run of her words counts. Once she has stopped, the
 * user may well answer with her words ("merge it" to "Shall I merge it?"),
 * so only a longer run does. A long remark with a word misheard still
 * counts when nearly all of it is hers.
 */
export function echoes(heard: string, said: string[], speaking: boolean): boolean {
  const hers = words(said.join(" "));
  const mine = ` ${hers.join(" ")} `;
  const theirs = words(heard);
  if (!theirs.length || !hers.length) return false;
  if (!speaking && theirs.length < 3) return false;
  const within = (part: string[]) => mine.includes(` ${part.join(" ")} `);
  if (within(theirs)) return true;
  if (theirs.length < 5) return false;
  if (within(theirs.slice(1)) || within(theirs.slice(0, -1))) return true;
  const known = new Set(hers);
  return theirs.filter((word) => known.has(word)).length / theirs.length >= 0.8;
}

/**
 * Whether what was heard while she spoke is more likely her voice, misheard,
 * than the user's: that share of its words, or more, are ones she just said,
 * in any order. Short words are left out of the count, as everyone says
 * "the" and "is". A remark still being said is judged by this before it
 * stops her, as its first words are the ones most often made out wrong.
 */
export function mostlyHers(heard: string, said: string[], share = 0.5): boolean {
  const telling = (list: string[]) => list.filter((word) => word.length > 3);
  const known = new Set(telling(words(said.join(" "))));
  const theirs = telling(words(heard));
  if (!theirs.length || !known.size) return false;
  return theirs.filter((word) => known.has(word)).length / theirs.length >= share;
}

/** Her name as speech recognition writes it: said like "Mica". */
const NAMES = "mayka|maika|maica|meika|mica|micah|myka|mika";
const CALLED = new RegExp(
  `^(?:(?:hey|hi|hello|ok|okay|yo|um|uh)[\\s,.!]+)*(?:${NAMES})(?![a-z'’-])[^a-z0-9]*`,
  "i",
);

/**
 * What the user asks of her in a remark that calls her by name ("Hey Mayka,
 * what is running?"), and null for a remark that does not begin with her
 * name: on a call standing by, that one is not for her.
 */
export function calledFor(remark: string): string | null {
  const text = remark.replace(/^[^a-z0-9]+/i, "");
  const called = CALLED.exec(text);
  return called ? text.slice(called[0].length).trim() : null;
}
