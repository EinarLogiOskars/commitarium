import { useEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";

// The full detail of something shown compactly, over the page in the app's
// modal card. ✕, Escape, or a click outside the card dismisses it. It renders
// on the document body: an opener can sit inside a panel that slides or clips
// (the phone's rail), and a fixed layer inside one is placed against that
// panel rather than the screen.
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

  return createPortal(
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
    </div>,
    document.body,
  );
}
