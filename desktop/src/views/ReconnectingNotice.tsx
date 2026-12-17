import { useSyncExternalStore } from "react";
import { isReconnecting, onReconnecting } from "../api/client";

/** A quiet note while a read waits for the server to answer again, as after
 * the phone comes back from the background; an error shows only once the
 * reads give up (api/client.ts). */
export function ReconnectingNotice() {
  const waiting = useSyncExternalStore(onReconnecting, isReconnecting);
  if (!waiting) return null;
  return (
    <div className="reconnecting" role="status">
      <span className="reconnecting__spinner" aria-hidden />
      Reconnecting…
    </div>
  );
}
