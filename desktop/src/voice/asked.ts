// A call asked for from outside the chat: a notification's Call Mayka button
// opens the chat the work came from and starts a call there. The chat takes
// the request once it shows that conversation.

let asked: string | null = null;

export const CALL_ASKED = "commitarium:call-asked";

/** Asks for a call in the chat of this scope (a project, a workspace, or the
 * top level). */
export function askForCall(scope: string): void {
  asked = scope;
  window.dispatchEvent(new Event(CALL_ASKED));
}

/** Whether a call was asked for in this scope; asked once, taken once. */
export function takeCallAsked(scope: string): boolean {
  if (asked !== scope) return false;
  asked = null;
  return true;
}
