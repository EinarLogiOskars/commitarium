import { useState } from "react";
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
}: {
  state: CallState;
  heard: string;
  map: CallMap;
  focus: CallFocus | null;
  /** The one project the call is about, where it is about one. */
  only?: string;
  /** Opens a project in the app. */
  onOpen?: (project: string) => void;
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
}: {
  project: MapProject;
  workspace?: string;
  onOpen?: () => void;
}) {
  const live = project.orders.filter((order) => order.light !== "done");
  const done = project.orders.length - live.length + project.older;
  return (
    <div className="call-card" role="status">
      <div className="call-card__head">
        <strong>{project.name}</strong>
        {workspace && <span className="muted">{workspace}</span>}
      </div>
      {live.length === 0 && <p className="muted call-card__line">Nothing is running here.</p>}
      {live.slice(0, NAMED).map((order) => (
        <p key={order.id} className="call-card__line">
          <span className={`call-card__dot call-card__dot--${order.light}`} aria-hidden="true" />
          <span className="call-card__title">{order.title}</span>
          <span className={order.light === "waiting" ? "call-card__waits" : "muted"}>
            {order.light === "waiting" ? "Waits for you" : order.step}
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
