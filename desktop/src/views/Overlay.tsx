import { useEffect, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

// The full detail of something shown compactly, over the page in the app's
// modal card. ✕, Escape, or a click outside the card dismisses it. It renders
// at the top of the window it was opened in (the shell, or an app's window):
// an opener can sit inside a panel that slides (the phone's rail), and a fixed
// layer inside one is placed against that panel rather than the screen. It
// stays inside the window's root so the phone's own dialog look still applies.
export function Overlay({
  title,
  onClose,
  children,
  wide = false,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  /** Most of the window, for a document to read. */
  wide?: boolean;
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  // Found from a marker left where the overlay was opened.
  const [marker, setMarker] = useState<HTMLElement | null>(null);
  const home = marker?.closest(".shell, .app-window");

  const layer = (
    <div
      className="modal"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className={`modal__card overlay ${wide ? "overlay--wide" : ""}`}
        role="dialog"
        aria-modal="true"
        aria-label={title}
      >
        <div className="overlay__head">
          <h2>{title}</h2>
          <button className="ghost overlay__close" onClick={onClose} aria-label="Close">
            ✕
          </button>
        </div>
        {children}
      </div>
    </div>
  );
  return (
    <>
      <span hidden ref={setMarker} />
      {marker && (home ? createPortal(layer, home) : layer)}
    </>
  );
}
