import { useEffect, useState, type ReactNode } from "react";
import { CallGraphic } from "./CallGraphic";
import {
  waitWays,
  type CallDeed,
  type CallFocus,
  type CallMap,
  type MapAsk,
  type MapOrder,
  type MapProject,
  type MapQuestion,
} from "./callMap";
import type { CallState } from "./useCall";

/** Does what the user pressed; a failure is told in the card. */
type Does = (deed: CallDeed) => Promise<void> | void;

/**
 * The call's picture with what it says of the project it is inside of: its
 * name, what runs in it and what waits for the user, each settled by a
 * press right there. What Mayka asks that belongs to no project shows while
 * the picture is inside none.
 */
export function CallPicture({
  state,
  heard,
  map,
  focus,
  only,
  lit,
  onOpen,
  decisionFor,
  onDeed,
  onApp,
}: {
  state: CallState;
  heard: string;
  map: CallMap;
  focus: CallFocus | null;
  /** The one project the call is about, where it is about one. */
  only?: string;
  /** Projects she names together: each lights up where it is. */
  lit?: string[];
  /** Opens a project in the app, or one of its work orders. */
  onOpen?: (project: string, order?: string) => void;
  /** Her cards and questions that wait in a project (or in none: null), as
   * the chat draws them. Without it the picture draws its own short ones
   * from the map (the call's own window). */
  decisionFor?: (project: string | null) => ReactNode;
  onDeed?: Does;
  /** Brings the app forward with what waits: for a card a press here does
   * not settle. */
  onApp?: () => void;
}) {
  const [inside, setInside] = useState<string | null>(null);
  const project = map.projects.find((candidate) => candidate.id === inside);
  const own = (of: string | null) =>
    decisionFor ? null : (
      <OwnCards
        asks={(map.asks ?? []).filter((ask) => (ask.project ?? null) === of)}
        questions={of === null ? (map.questions ?? []) : []}
        onDeed={onDeed}
        onApp={onApp}
      />
    );
  const loose = decisionFor
    ? decisionFor(null)
    : (map.asks ?? []).some((ask) => !ask.project) || (map.questions ?? []).length > 0
      ? own(null)
      : null;
  return (
    <div className="call-picture">
      <CallGraphic
        className="call-screen__graphic"
        state={state}
        heard={heard}
        map={map}
        focus={focus}
        only={only}
        lit={lit}
        onInside={setInside}
        onOpen={onOpen}
      />
      {project ? (
        <CallCard
          project={project}
          workspace={map.groups.find((group) => group.id === project.group)?.name}
          onOpen={onOpen && only === undefined ? () => onOpen(project.id) : undefined}
          decision={
            project.asked ? (decisionFor ? decisionFor(project.id) : own(project.id)) : null
          }
          onDeed={onDeed}
        />
      ) : (
        loose && (
          <div className="call-card" role="status">
            <div className="call-card__head">
              <strong>Mayka asks</strong>
            </div>
            <div className="call-card__decision">{loose}</div>
          </div>
        )
      )}
    </div>
  );
}

/** One press at a time, and what went wrong said where it was pressed. */
function usePress(onDeed?: Does) {
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // A press that goes to another window has no answer: the map shows it.
  useEffect(() => {
    if (!busy) return;
    const timer = window.setTimeout(() => setBusy(null), 8000);
    return () => window.clearTimeout(timer);
  }, [busy]);
  const press = (key: string, deed: CallDeed) => {
    if (!onDeed || busy) return;
    setBusy(key);
    setError(null);
    const done = onDeed(deed);
    if (done)
      done.then(
        () => setBusy(null),
        (e: unknown) => {
          setBusy(null);
          setError(e instanceof Error ? e.message : String(e));
        },
      );
  };
  return { busy, error, press };
}

/** Her cards and questions in short, for where the chat's own are not. */
function OwnCards({
  asks,
  questions,
  onDeed,
  onApp,
}: {
  asks: MapAsk[];
  questions: MapQuestion[];
  onDeed?: Does;
  onApp?: () => void;
}) {
  const { busy, error, press } = usePress(onDeed);
  // Her questions are answered together, so she hears them in one turn:
  // sent with the pick that answers the last of them.
  const [picked, setPicked] = useState<Record<string, number>>({});
  const pick = (question: string, option: number) => {
    const now = { ...picked, [question]: option };
    setPicked(now);
    if (questions.some((each) => now[each.id] === undefined)) return;
    press("answers", {
      do: "answers",
      message: questions[0].message,
      answers: questions.map((each) => ({ question: each.id, option: now[each.id] })),
    });
  };
  return (
    <>
      {asks.map((ask) => (
        <div key={ask.id} className="call-ask">
          <strong>{ask.title}</strong>
          {ask.detail && <p className="muted call-ask__detail">{ask.detail}</p>}
          <div className="call-ask__buttons">
            {ask.inApp ? (
              <button className="primary" onClick={onApp}>
                Look at it in the app
              </button>
            ) : (
              <button
                className="primary"
                disabled={busy !== null}
                onClick={() => press(ask.id, { do: "card", id: ask.id, yes: true })}
              >
                {busy === ask.id ? "Working…" : "Approve"}
              </button>
            )}
            <button
              className="ghost"
              disabled={busy !== null}
              onClick={() => press(`no:${ask.id}`, { do: "card", id: ask.id, yes: false })}
            >
              Set aside
            </button>
          </div>
        </div>
      ))}
      {questions.map((question) => (
        <div key={question.id} className="call-ask">
          <strong>{question.text}</strong>
          <div className="call-ask__buttons">
            {question.options.map((option, index) => (
              <button
                key={option}
                className={
                  (picked[question.id] ?? question.suggested) === index ? "primary" : "ghost"
                }
                aria-pressed={picked[question.id] === index}
                disabled={busy !== null}
                onClick={() => pick(question.id, index)}
              >
                {option}
              </button>
            ))}
          </div>
        </div>
      ))}
      {error && <p className="call-card__error">{error}</p>}
    </>
  );
}

/** How many of a project's work orders the card names. */
const NAMED = 4;

function CallCard({
  project,
  workspace,
  onOpen,
  decision,
  onDeed,
}: {
  project: MapProject;
  workspace?: string;
  onOpen?: () => void;
  decision?: ReactNode;
  onDeed?: Does;
}) {
  const { busy, error, press } = usePress(onDeed);
  const live = project.orders.filter((order) => order.light !== "done");
  const done = project.orders.length - live.length + project.older;
  const waits = (order: MapOrder) => {
    const wait = order.wait;
    if (!wait || !onDeed) return null;
    const ways = waitWays(wait);
    return (
      <div className="call-card__wait">
        {wait.detail && <p className="muted call-ask__detail">{wait.detail}</p>}
        {ways.length > 0 && (
          <div className="call-ask__buttons">
            {ways.map(({ how, label }, index) => (
              <button
                key={how}
                className={index === 0 ? "primary" : "ghost"}
                disabled={busy !== null}
                onClick={() => press(`${order.id}:${how}`, { do: "wait", wait, how })}
              >
                {busy === `${order.id}:${how}` ? "Working…" : label}
              </button>
            ))}
          </div>
        )}
      </div>
    );
  };
  return (
    <div className="call-card" role="status">
      <div className="call-card__head">
        <strong>{project.name}</strong>
        {workspace && <span className="muted">{workspace}</span>}
      </div>
      {decision && <div className="call-card__decision">{decision}</div>}
      {live.length === 0 && !project.asked && (
        <p className="muted call-card__line">Nothing is running here.</p>
      )}
      {live.slice(0, NAMED).map((order) => (
        <div key={order.id}>
          <p className="call-card__line">
            <span className={`call-card__dot call-card__dot--${order.light}`} aria-hidden="true" />
            <span className="call-card__title">{order.title}</span>
            <span className={order.light === "waiting" ? "call-card__waits" : "muted"}>
              {order.light === "waiting" ? (order.wait?.title ?? "Waits for you") : order.step}
            </span>
          </p>
          {waits(order)}
        </div>
      ))}
      {error && <p className="call-card__error">{error}</p>}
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
