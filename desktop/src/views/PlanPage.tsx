import { useCallback, useEffect, useState, type ReactNode } from "react";
import type { ResearchNote } from "../api/types";
import { buildPlan, deletePlan } from "../api/vision";
import { openAssistantOn } from "../attention/askAssistant";
import { ASSISTANT_CHANGED, OPEN_PLAN, WORK_CHANGED } from "./chatEvents";
import { Markdown } from "./Markdown";
import { Overlay } from "./Overlay";
import { DecisionGroups, ResearchList } from "./ProjectResearch";
import { useKeptPlans } from "./useKeptPlans";
import {
  checkPlanMessage,
  isBuilt,
  withoutTopic,
  writtenSlices,
  type ShownPlan,
} from "./visionPlans";

// A plan of the project (ADR-043): something Mayka wrote and the project
// keeps. One that is not started shows what it would build, with Build it
// and Delete; a built one is the record of what was built. The same view is
// a tab of the Vision page and, opened from the chat or the project's cards,
// an overlay.

/** Builds a plan: its slices become vision items and Mayka builds them. The
 * project's pages, cards and chats reload. */
export async function buildKeptPlan(projectId: string, planId: string): Promise<void> {
  await buildPlan(projectId, planId, true);
  window.dispatchEvent(new Event(WORK_CHANGED));
  window.dispatchEvent(new Event(ASSISTANT_CHANGED));
}

export function PlanView({
  projectId,
  plan,
  research,
  builtSlices,
  onChanged,
  onDeleted,
  onAsked,
}: {
  projectId: string;
  plan: ShownPlan;
  /** The project's research, to show what the plan used of it. */
  research: ResearchNote[];
  /** For a built plan: its slices as the vision has them, with how far each
   * has got, in place of the slices as they were written. */
  builtSlices?: ReactNode;
  onChanged?: () => void;
  onDeleted?: () => void;
  /** Mayka was asked about the plan: the chat is where that goes on. */
  onAsked?: () => void;
}) {
  const [busy, setBusy] = useState<null | "build" | "delete">(null);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const built = isBuilt(plan);
  const slices = writtenSlices(plan.items);
  // What it used: research by its title, and files by their names.
  const used = plan.uses.map((name) => name.trim().toLowerCase());
  const usedResearch = research.filter((note) => used.includes(note.title.trim().toLowerCase()));
  const usedOther = plan.uses.filter(
    (name) =>
      !usedResearch.some((note) => note.title.trim().toLowerCase() === name.trim().toLowerCase()),
  );

  const run = async (what: "build" | "delete", change: () => Promise<void>, then?: () => void) => {
    setBusy(what);
    setError(null);
    try {
      await change();
      (then ?? onChanged)?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };
  const build = () => void run("build", () => buildKeptPlan(projectId, plan.id));
  const remove = () =>
    void run(
      "delete",
      async () => {
        await deletePlan(projectId, plan.id);
        window.dispatchEvent(new Event(WORK_CHANGED));
        window.dispatchEvent(new Event(ASSISTANT_CHANGED));
      },
      onDeleted ?? onChanged,
    );
  const check = () => {
    openAssistantOn({ kind: "vision" }, checkPlanMessage(plan.title));
    onAsked?.();
  };

  return (
    <div className="plan-page">
      <div className="plan-page__bar">
        <span className={`pill ${built ? "pill--ok" : ""}`}>{built ? "Built" : "Not started"}</span>
        <span className="muted note">
          {built
            ? plan.built_at
              ? `Built ${new Date(plan.built_at).toLocaleString()}`
              : plan.derived
                ? "Read from the vision as it was written"
                : ""
            : `Written ${new Date(plan.updated_at).toLocaleString()}`}
          {plan.document_path ? ` · ${plan.document_path}` : ""}
        </span>
        <span className="plan-page__spacer" />
        {!built && (
          <>
            {plan.stale && (
              <button className="primary" onClick={check} disabled={busy !== null}>
                Check it first
              </button>
            )}
            <button
              className={plan.stale ? "ghost" : "primary"}
              onClick={build}
              disabled={busy !== null}
              title="Its slices join the vision and Mayka builds them, a work order each."
            >
              {busy === "build" ? "Starting…" : plan.stale ? "Build it anyway" : "Build it"}
            </button>
            <button className="ghost" onClick={() => setDeleting(true)} disabled={busy !== null}>
              Delete
            </button>
          </>
        )}
      </div>
      {!built && plan.stale && (
        <p className="banner banner--warn">
          This plan was written before later work was merged, so it may no longer fit the app as it
          is now.
        </p>
      )}
      {deleting && (
        <div className="banner plan-page__confirm" role="alertdialog" aria-label="Delete this plan">
          <span>
            Delete this plan? Only the plan goes: the research and mockups made on the way stay with
            the project.
          </span>
          <span className="row">
            <button className="danger" onClick={remove} disabled={busy !== null} autoFocus>
              {busy === "delete" ? "Deleting…" : "Delete the plan"}
            </button>
            <button className="ghost" onClick={() => setDeleting(false)} disabled={busy !== null}>
              Keep it
            </button>
          </span>
        </div>
      )}
      {error && <div className="banner banner--error">{error}</div>}
      {plan.goal && (
        <section className="panel vision__statement">
          <h3>Goal</h3>
          <Markdown text={plan.goal} />
        </section>
      )}
      {plan.document && (
        <section className="panel">
          <details className="planning__fold" open={!built}>
            <summary>
              <strong>The written plan</strong>
            </summary>
            <article className="plan-page__document">
              <Markdown text={plan.document} />
            </article>
          </details>
        </section>
      )}
      {builtSlices ??
        (slices.length > 0 && (
          <section className="panel">
            <h3>Slices</h3>
            {!built && (
              <p className="muted note">
                What Build it adds to the vision, each built as a work order.
              </p>
            )}
            <ul className="vision__items">
              {slices.map((slice) => (
                <li
                  key={slice.label}
                  className={`vision__item ${slice.sub ? "plan-page__sub" : ""}`}
                >
                  <div className="vision__row">
                    <span className="vision__label">{slice.label}</span>
                    <div className="vision__text">
                      <strong>{slice.title}</strong>
                      {slice.description && <p className="muted note">{slice.description}</p>}
                    </div>
                    {slice.later && !slice.sub && <span className="muted note">Can wait</span>}
                  </div>
                </li>
              ))}
            </ul>
          </section>
        ))}
      {(plan.decisions.length > 0 || !plan.derived) && (
        <section className="panel">
          <h3>Decisions</h3>
          <DecisionGroups lines={plan.decisions} empty="None recorded." />
        </section>
      )}
      {plan.open_questions.length > 0 && (
        <section className="panel">
          <h3>{built ? "Left open" : "Open questions"}</h3>
          <p className="muted note">
            {built
              ? "Built with Mayka's suggested default for each."
              : "Still open, or assumed. Tell Mayka in the chat to settle any of them."}
          </p>
          <ul className="planning__list planning__list--open">
            {plan.open_questions.map((q) => (
              <li key={q}>{withoutTopic(q)}</li>
            ))}
          </ul>
        </section>
      )}
      {plan.stack && (
        <section className="panel">
          <h3>Stack</h3>
          <p className="note">
            {plan.stack.frameworks || plan.stack.presets.join(", ")}
            {plan.stack.frameworks && (
              <span className="muted"> · {plan.stack.presets.join(", ")}</span>
            )}
          </p>
        </section>
      )}
      {plan.uses.length > 0 && (
        <section className="panel">
          <h3>What it used</h3>
          <p className="muted note">
            Research and files the plan was written from. They are the project&apos;s, and stay
            whatever happens to the plan.
          </p>
          <ResearchList notes={usedResearch} empty={null} />
          {usedOther.length > 0 && (
            <ul className="planning__list">
              {usedOther.map((name) => (
                <li key={name}>{name}</li>
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  );
}

/** A plan over the page: the chat's line for a written plan and the
 * project's cards send OPEN_PLAN with the plan's ID, and this opens it in
 * an Overlay. One is mounted per project screen. */
export function PlanOverlay({ projectId }: { projectId: string }) {
  // The plan opened, and the project it was opened in: another project's
  // screen does not show it.
  const [opened, setOpened] = useState<{ projectId: string; planId: string } | null>(null);
  const close = useCallback(() => setOpened(null), []);
  useEffect(() => {
    const open = (event: Event) => {
      const planId = (event as CustomEvent<string>).detail;
      if (typeof planId === "string" && planId) setOpened({ projectId, planId });
    };
    window.addEventListener(OPEN_PLAN, open);
    return () => window.removeEventListener(OPEN_PLAN, open);
  }, [projectId]);
  if (opened?.projectId !== projectId) return null;
  return <OpenedPlan projectId={projectId} planId={opened.planId} onClose={close} />;
}

function OpenedPlan({
  projectId,
  planId,
  onClose,
}: {
  projectId: string;
  planId: string;
  onClose: () => void;
}) {
  const { kept, reload } = useKeptPlans(projectId);
  const plan = kept?.plans.find((p) => p.id === planId);
  return (
    <Overlay title={plan?.title ?? "Plan"} onClose={onClose}>
      {kept === undefined ? (
        <p className="muted">Loading…</p>
      ) : plan ? (
        <PlanView
          projectId={projectId}
          plan={plan}
          research={kept.research}
          onChanged={reload}
          onDeleted={onClose}
          onAsked={onClose}
        />
      ) : (
        <p className="muted">This plan was deleted.</p>
      )}
    </Overlay>
  );
}
