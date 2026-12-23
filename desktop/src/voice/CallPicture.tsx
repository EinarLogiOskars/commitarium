import { useState, type ReactNode } from "react";
import { CallGraphic } from "./CallGraphic";
import type { CallFocus, CallMap, MapProject } from "./callMap";
import type { CallState } from "./useCall";

/**
 * The call's picture with what it says of the project it is inside of: its
 * name, what runs in it and what waits for the user.
 */
export function CallPicture({
  state,
  heard,
  map,
  focus,
  only,
  onOpen,
  decisionFor,
  onAsked,
}: {
  state: CallState;
  heard: string;
  map: CallMap;
  focus: CallFocus | null;
  /** The one project the call is about, where it is about one. */
  only?: string;
  /** Opens a project in the app. */
  onOpen?: (project: string) => void;
  /** The card of Mayka's that waits for the user's yes in a project, as
   * the chat draws it: approved or set aside right here. */
  decisionFor?: (project: string) => ReactNode;
  /** Where that card cannot be drawn (the call's own window): asks the app
   * to show it. */
  onAsked?: () => void;
}) {
  const [inside, setInside] = useState<string | null>(null);
  const project = map.projects.find((candidate) => candidate.id === inside);
  return (
    <div className="call-picture">
      <CallGraphic
        className="call-screen__graphic"
        state={state}
        heard={heard}
        map={map}
        focus={focus}
        only={only}
        onInside={setInside}
        onOpen={onOpen}
      />
      {project && (
        <CallCard
          project={project}
          workspace={map.groups.find((group) => group.id === project.group)?.name}
          onOpen={onOpen && only === undefined ? () => onOpen(project.id) : undefined}
          decision={project.asked ? decisionFor?.(project.id) : undefined}
          onAsked={project.asked ? onAsked : undefined}
        />
      )}
    </div>
  );
}

/** How many of a project's work orders the card names. */
const NAMED = 4;

function CallCard({
  project,
  workspace,
  onOpen,
  decision,
  onAsked,
}: {
  project: MapProject;
  workspace?: string;
  onOpen?: () => void;
  decision?: ReactNode;
  onAsked?: () => void;
}) {
  const live = project.orders.filter((order) => order.light !== "done");
  const done = project.orders.length - live.length + project.older;
  return (
    <div className="call-card" role="status">
      <div className="call-card__head">
        <strong>{project.name}</strong>
        {workspace && <span className="muted">{workspace}</span>}
      </div>
      {decision ? (
        <div className="call-card__decision">{decision}</div>
      ) : (
        onAsked && (
          <button className="call-bar__waiting" onClick={onAsked}>
            Mayka asks for your yes
          </button>
        )
      )}
      {live.length === 0 && !project.asked && (
        <p className="muted call-card__line">Nothing is running here.</p>
      )}
      {live.slice(0, NAMED).map((order) => (
        <p key={order.id} className="call-card__line">
          <span className={`call-card__dot call-card__dot--${order.light}`} aria-hidden="true" />
          <span className="call-card__title">{order.title}</span>
          <span className={order.light === "waiting" ? "call-card__waits" : "muted"}>
            {order.light === "waiting" ? (order.waits ?? "Waits for you") : order.step}
          </span>
        </p>
      ))}
      <p className="muted call-card__foot">
        {[live.length > NAMED && `${live.length - NAMED} more`, done > 0 && `${done} finished`]
          .filter(Boolean)
          .join(" · ")}
        {onOpen && (
          <button className="ghost" onClick={onOpen}>
            Open project
          </button>
        )}
      </p>
    </div>
  );
}
