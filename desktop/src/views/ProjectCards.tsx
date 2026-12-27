import { connectedServer } from "../connection";
import { useCallback, useEffect, useMemo, useState } from "react";
import { getAgentsAtWork, getLooseAgentsAtWork } from "../api/projects";
import { ApiError } from "../api/client";
import { listFeatures } from "../api/features";
import { getProjectToolchain } from "../api/toolchains";
import type {
  AgentAtWork,
  AttentionItem,
  Feature,
  PlanRecord,
  Project,
  ProjectToolchain,
  RunningWorkOrder,
  Vision,
} from "../api/types";
import { getVision } from "../api/vision";
import { openAppWindow, openExternal } from "../ipc";
import { WORK } from "../vocab";
import { WORK_CHANGED } from "./ChatView";
import { openPlan } from "./chatEvents";
import { ActivityDot } from "./chatActivity";
import { CompactProjectSync } from "./ProjectSyncCard";
import { DeployCard } from "./DeployCard";
import { GitRemote } from "./GitRemote";
import { Overlay } from "./Overlay";
import { OutputsCard } from "./Outputs";
import { buildKeptPlan, PlanOverlay } from "./PlanPage";
import { useKeptPlans } from "./useKeptPlans";
import { unbuiltPlans } from "./visionPlans";
import {
  agentLabel,
  agentRoleLabel,
  agentSubject,
  priorityProgress,
  shownAgents,
  workBoard,
  type WorkRow,
} from "./projectCardData";
import type { PageMode, PageTarget } from "./pageTarget";
import { useModelName } from "./useModelName";
import { hasNoPage, NO_PAGE, PREVIEW_STATE, primaryUrl, usePreview } from "./usePreview";

const POLL_MS = 10_000;

// The cards beside a project's chat (ADR-038): the project, its work orders,
// the agents at work, the preview, and sync. They read the same records the
// project's pages do, again every few seconds and whenever the assistant
// changes work. Their links open those pages in the centre.
export function ProjectCards({
  projectId,
  project,
  chat,
  attention,
  onOpenPage,
}: {
  projectId: string;
  /** The project from the shell's list; undefined while it loads. */
  project: Project | undefined;
  /** The chat on screen, where Sync asks Mayka. */
  chat: string | undefined;
  attention: { items: AttentionItem[]; running: RunningWorkOrder[] };
  /** Opens one of the project's pages in the centre, over the chat. */
  onOpenPage: (page: PageTarget) => void;
}) {
  const data = useProjectData(projectId);
  const items = useMemo(
    () => attention.items.filter((i) => i.project_id === projectId),
    [attention.items, projectId],
  );
  const running = useMemo(
    () => attention.running.filter((r) => r.project_id === projectId),
    [attention.running, projectId],
  );
  const open = (mode: PageMode) => onOpenPage({ mode });
  const openOrder = (orderId: string) => onOpenPage({ mode: "order", orderId });
  const agents = useAgentsAtWork(projectId);
  const hasRepo = !!project?.forgejo_repository;

  return (
    <>
      {/* A plan opens over the page, from the Plans card or the chat (OPEN_PLAN). */}
      <PlanOverlay projectId={projectId} />
      <PlansCard projectId={projectId} />
      <ProjectCard data={data} hasRepo={hasRepo} onOpen={open} />
      <WorkOrdersCard
        features={data.features}
        items={items}
        running={running}
        agents={agents}
        onOpen={openOrder}
        onNew={() => open("new")}
        onAll={() => open("work")}
        onGraph={() => open("graph")}
      />
      <AgentsCard agents={agents} onOpen={openOrder} />
      <OutputsCard owner={projectId} />
      {hasRepo && (
        <PreviewCard
          projectId={projectId}
          appName={project?.app ? project.name : undefined}
          name={project?.name ?? ""}
          toolchain={data.toolchain}
          onOpenPage={() => open("preview")}
        />
      )}
      {/* A server deploys apps to the internet; this computer opens them in windows. */}
      {hasRepo && connectedServer() && (
        <DeployCard projectId={projectId} onOpenPage={() => open("deployment")} />
      )}
      {/* On a server, the code syncs with a linked repository. */}
      {hasRepo && connectedServer() && (
        <section className="shell-card">
          <h2 className="shell-card__head">Linked repository</h2>
          <GitRemote projectId={projectId} compact />
        </section>
      )}
      {/* Sync works with a folder on this computer, so a server's projects have none. */}
      {hasRepo && !connectedServer() && (
        <section className="shell-card">
          <h2 className="shell-card__head">Sync</h2>
          <CompactProjectSync projectId={projectId} chat={chat} onOpenFull={() => open("sync")} />
        </section>
      )}
    </>
  );
}

interface ProjectData {
  features: Feature[] | null;
  /** null when the project has no vision yet; undefined until read. */
  vision: Vision | null | undefined;
  toolchain: ProjectToolchain | null;
}

// The shell mounts the cards afresh for each project, so nothing here resets.
function useProjectData(projectId: string): ProjectData {
  const [features, setFeatures] = useState<Feature[] | null>(null);
  const [vision, setVision] = useState<Vision | null | undefined>(undefined);
  const [toolchain, setToolchain] = useState<ProjectToolchain | null>(null);

  const load = useCallback(() => {
    listFeatures(projectId)
      .then(setFeatures)
      .catch(() => undefined);
    getVision(projectId)
      .then(setVision)
      .catch((e) => {
        if (e instanceof ApiError && e.status === 404) setVision(null);
      });
    // Absent on older coordinators: the card then shows no stack.
    getProjectToolchain(projectId)
      .then(setToolchain)
      .catch(() => undefined);
  }, [projectId]);

  useEffect(() => {
    load();
    const timer = setInterval(load, POLL_MS);
    window.addEventListener(WORK_CHANGED, load);
    return () => {
      clearInterval(timer);
      window.removeEventListener(WORK_CHANGED, load);
    };
  }, [load]);

  return { features, vision, toolchain };
}

function ProjectCard({
  data,
  hasRepo,
  onOpen,
}: {
  data: ProjectData;
  hasRepo: boolean;
  onOpen: (mode: PageMode) => void;
}) {
  const { vision, features, toolchain } = data;
  const progress = vision && features ? priorityProgress(vision.plan, features) : [];
  // The stack the project runs on, or the one its vision recommends before
  // it is set up.
  const tools =
    toolchain?.status === "configured"
      ? Object.entries(toolchain.tools).map(([tool, version]) => `${tool} ${version}`)
      : (vision?.plan.stack?.presets ?? []);
  const frameworks = vision?.plan.stack?.frameworks;

  return (
    <section className="shell-card">
      <h2 className="shell-card__head">Project</h2>
      {vision === undefined ? (
        <p className="muted shell-card__text">Loading…</p>
      ) : vision === null ? (
        <p className="muted shell-card__text">No plan yet. The vision says what to build first.</p>
      ) : progress.length === 0 ? (
        <p className="muted shell-card__text">The plan has nothing in it yet.</p>
      ) : (
        <ul className="shell-progress" aria-label="Progress by priority">
          {progress.map((p) => (
            <li key={p.level} className="shell-progress__row">
              <span className="shell-progress__level">P{p.level}</span>
              <span className="shell-progress__bar" aria-hidden>
                <span
                  className={`shell-progress__fill ${p.done === p.total ? "shell-progress__fill--done" : ""}`}
                  style={{ width: `${(p.done / p.total) * 100}%` }}
                />
              </span>
              <span className="muted shell-progress__count">
                {p.done}/{p.total}
              </span>
            </li>
          ))}
        </ul>
      )}
      {(tools.length > 0 || frameworks) && (
        <div className="shell-stack">
          {tools.map((tool) => (
            <span key={tool} className="pill shell-stack__tool">
              {tool}
            </span>
          ))}
          {frameworks && (
            <p className="muted shell-card__text shell-stack__frameworks" title={frameworks}>
              {frameworks}
            </p>
          )}
        </div>
      )}
      <div className="shell-card__links">
        <button className="shell-card__link" onClick={() => onOpen("vision")}>
          {vision === null ? "Plan it" : "Open the vision"}
        </button>
        {toolchain?.status === "needs_setup" ? (
          <button className="shell-card__link" onClick={() => onOpen("stack")}>
            Set up the stack
          </button>
        ) : (
          toolchain && (
            <button className="shell-card__link" onClick={() => onOpen("stack")}>
              Stack
            </button>
          )
        )}
        {hasRepo && (
          <button className="shell-card__link" onClick={() => onOpen("repository")}>
            Repository
          </button>
        )}
        <button className="shell-card__link" onClick={() => onOpen("settings")}>
          Settings
        </button>
      </div>
    </section>
  );
}

function WorkOrdersCard({
  features,
  items,
  running,
  agents,
  onOpen,
  onNew,
  onAll,
  onGraph,
}: {
  features: Feature[] | null;
  items: AttentionItem[];
  running: RunningWorkOrder[];
  agents: AgentAtWork[] | null;
  onOpen: (featureId: string) => void;
  onNew: () => void;
  /** Every work order and session, done ones included. */
  onAll: () => void;
  onGraph: () => void;
}) {
  const board = useMemo(
    () => (features ? workBoard(features, items, running, agents ?? []) : null),
    [features, items, running, agents],
  );

  return (
    <section className="shell-card">
      <div className="shell-card__top">
        <h2 className="shell-card__head">Work orders</h2>
        {board && board.total > 0 && (
          <span className="muted shell-card__meta">
            {board.done} of {board.total} done
          </span>
        )}
      </div>
      {!board ? (
        <p className="muted shell-card__text">Loading…</p>
      ) : board.total === 0 ? (
        <p className="muted shell-card__text">None yet. Ask in the chat for something to build.</p>
      ) : (
        <>
          {board.running.length + board.slotWaiting > 0 && (
            <p className="muted shell-card__sub">
              {board.running.length} working
              {board.slotWaiting > 0 && ` · ${board.slotWaiting} waiting for a free slot`}
            </p>
          )}
          {board.running.length + board.waiting.length > 0 ? (
            <ul className="shell-orders">
              {[...board.running, ...board.waiting].map((row) => (
                <OrderRow key={row.id} row={row} onOpen={onOpen} />
              ))}
            </ul>
          ) : (
            board.queue.length === 0 && (
              <p className="muted shell-card__text">Nothing is running now.</p>
            )
          )}
          {board.queue.length > 0 && (
            <>
              <p className="muted shell-card__sub">Waiting to merge, one at a time</p>
              <ol className="shell-orders">
                {board.queue.map((q) => (
                  <li key={q.id}>
                    <button className="shell-order" onClick={() => onOpen(q.id)} title={q.title}>
                      <span className="shell-order__place">{q.place}</span>
                      <span className="shell-order__text">
                        <span className="shell-order__title">{q.title}</span>
                      </span>
                    </button>
                  </li>
                ))}
              </ol>
            </>
          )}
          {board.notStarted > 0 && (
            <p className="muted shell-card__sub">{board.notStarted} not started</p>
          )}
        </>
      )}
      <div className="shell-card__links">
        <button className="shell-card__link" onClick={onNew}>
          + {WORK.newAction}
        </button>
        <button
          className="shell-card__link"
          onClick={onAll}
          title="Every work order and session, done ones too"
        >
          All work
        </button>
        <button
          className="shell-card__link"
          onClick={onGraph}
          title="The project's work as a graph, live and all its history"
        >
          Graph
        </button>
      </div>
    </section>
  );
}

function OrderRow({ row, onOpen }: { row: WorkRow; onOpen: (featureId: string) => void }) {
  return (
    <li>
      <button className="shell-order" onClick={() => onOpen(row.id)} title={row.reason}>
        <ActivityDot
          activity={row.tone === "running" ? "running" : row.tone === "you" ? "waiting" : "idle"}
        />
        <span className="shell-order__text">
          <span className="shell-order__title">{row.title}</span>
          <span
            className={`shell-order__reason ${row.tone === "you" ? "shell-order__reason--you" : ""}`}
          >
            {row.tone === "you" ? `Needs you: ${row.reason}` : row.reason}
          </span>
        </span>
      </button>
    </li>
  );
}

// The agents at work in the project, read again every few seconds and
// whenever the assistant changes work. null until the first read.
function useAgentsAtWork(projectId: string | null): AgentAtWork[] | null {
  const [agents, setAgents] = useState<AgentAtWork[] | null>(null);
  const load = useCallback(() => {
    (projectId ? getAgentsAtWork(projectId) : getLooseAgentsAtWork())
      .then((r) => setAgents(r.agents ?? []))
      // An older coordinator has no such route: the card says nobody works.
      .catch((e) => {
        if (e instanceof ApiError && e.status === 404) setAgents([]);
      });
  }, [projectId]);
  useEffect(() => {
    load();
    const timer = setInterval(load, POLL_MS);
    window.addEventListener(WORK_CHANGED, load);
    return () => {
      clearInterval(timer);
      window.removeEventListener(WORK_CHANGED, load);
    };
  }, [load]);
  return agents;
}

/** The helpers at work for the chats outside any project
 * (HELPERS_PLAN.md): the Agents card, shown only while there are any. */
export function LooseAgentsCard() {
  const agents = useAgentsAtWork(null);
  if (!agents?.length) return null;
  return <AgentsCard agents={agents} onOpen={() => undefined} />;
}

// A small card per agent at work, two to a row, pulsing while the agent
// works. "All" opens every one of them as a grid once there are more than
// fit.
function AgentsCard({
  agents,
  onOpen,
}: {
  agents: AgentAtWork[] | null;
  onOpen: (featureId: string) => void;
}) {
  const modelName = useModelName();
  const [showAll, setShowAll] = useState(false);
  const working = agents?.filter((a) => a.working).length ?? 0;
  const { shown, more } = shownAgents(agents ?? []);
  const tile = (agent: AgentAtWork) => (
    <AgentTile
      key={agent.id}
      agent={agent}
      model={modelName(agent.model)}
      onOpen={(id) => {
        setShowAll(false);
        onOpen(id);
      }}
    />
  );

  return (
    <section className="shell-card">
      <div className="shell-card__top">
        <h2 className="shell-card__head">Agents</h2>
        {working > 0 && <span className="muted shell-card__meta">{working} working</span>}
      </div>
      {agents === null ? (
        <p className="muted shell-card__text">Loading…</p>
      ) : agents.length === 0 ? (
        <p className="muted shell-card__text">No agents at work right now.</p>
      ) : (
        <ul className="shell-agents">{shown.map(tile)}</ul>
      )}
      {more > 0 && (
        <button className="shell-card__link shell-agents__all" onClick={() => setShowAll(true)}>
          All ({agents?.length})
        </button>
      )}
      {showAll && agents && (
        <Overlay title="Agents at work" onClose={() => setShowAll(false)}>
          <ul className="shell-agents shell-agents--all">{agents.map(tile)}</ul>
        </Overlay>
      )}
    </section>
  );
}

function AgentTile({
  agent,
  model,
  onOpen,
}: {
  agent: AgentAtWork;
  model: string;
  onOpen: (featureId: string) => void;
}) {
  const subject = agentSubject(agent);
  const status = agent.working ? "Working now" : (agent.detail ?? "Idle");
  const body = (
    <>
      <span className="shell-agent__name">
        <ActivityDot activity={agent.working ? "running" : "idle"} />
        <span className="shell-agent__text">{agentLabel(agent)}</span>
      </span>
      {model && <span className="shell-agent__text shell-agent__model">{model}</span>}
      <span className="shell-agent__text shell-agent__role">{agentRoleLabel(agent.role)}</span>
      {subject && <span className="shell-agent__text shell-agent__subject">{subject}</span>}
    </>
  );
  const className = `shell-agent ${agent.working ? "shell-agent--working" : ""}`;
  const title = subject ? `${subject}: ${status}` : status;
  return (
    <li>
      {agent.work_order_id ? (
        <button className={className} title={title} onClick={() => onOpen(agent.work_order_id!)}>
          {body}
        </button>
      ) : (
        <div className={className} title={title}>
          {body}
        </div>
      )}
    </li>
  );
}

// The preview rail item as a card: its state, Run or Open, Stop, and the
// full Preview page for anything more (setup, logs, data).
function PreviewCard({
  projectId,
  appName,
  name,
  toolchain,
  onOpenPage,
}: {
  projectId: string;
  /** An app's preview opens in its own window. */
  appName?: string;
  /** The project's name, the title of its window. */
  name: string;
  toolchain: ProjectToolchain | null;
  onOpenPage: () => void;
}) {
  const preview = usePreview(projectId, undefined, appName);
  const state = preview.status?.state ?? "stopped";
  const shown = PREVIEW_STATE[state];
  const url = state === "running" ? primaryUrl(preview.status) : null;
  const active = state === "running" || state === "starting";
  // Like the Preview page, a preview can run once the stack is set up.
  const runnable = toolchain?.status === "configured";

  return (
    <section className="shell-card">
      <div className="shell-card__top">
        <h2 className="shell-card__head">Preview</h2>
        <span className="shell-card__meta shell-preview__state">
          <span
            className={`dot dot--${shown.tone} ${shown.pulse ? "dot--pulse" : ""}`}
            aria-hidden
          />
          {shown.label}
        </span>
      </div>
      {url && (
        <p className="muted shell-card__text shell-preview__url" title={url}>
          {url}
        </p>
      )}
      {state === "running" && hasNoPage(preview.status) && (
        <p className="muted shell-card__text">{NO_PAGE}</p>
      )}
      {!runnable && !active && (
        <p className="muted shell-card__text">The preview runs once the project is set up.</p>
      )}
      {preview.error && <p className="sync-card__error">{preview.error}</p>}
      <div className="row shell-preview__actions">
        {url && (
          <button
            className="primary"
            onClick={() => void openAppWindow(projectId, name, { preview: true })}
            title="Open the preview in its own Commitarium window"
          >
            Open
          </button>
        )}
        {runnable && state !== "starting" && (
          <button className={url ? "ghost" : "primary"} onClick={() => void preview.start()}>
            {state === "running" ? "Restart" : state === "failed" ? "Try again" : "Run"}
          </button>
        )}
        {active && (
          <button className="ghost" onClick={() => void preview.stop()}>
            Stop
          </button>
        )}
      </div>
      <div className="row shell-preview__links">
        {url && (
          <button className="shell-card__link" onClick={() => void openExternal(url)}>
            Open in browser ↗
          </button>
        )}
        <button className="shell-card__link" onClick={onOpenPage}>
          Preview page
        </button>
      </div>
    </section>
  );
}

/** The Plans card (ADR-043): the plans Mayka wrote that are not built yet,
 * the newest first, each to open and to build. Shown only while there is
 * one: a plan waits as long as the user likes, and holds nothing back. */
function PlansCard({ projectId }: { projectId: string }) {
  const { kept, reload } = useKeptPlans(projectId);
  const [building, setBuilding] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const plans = unbuiltPlans(kept?.plans ?? []);
  if (plans.length === 0) return null;
  const build = async (plan: PlanRecord) => {
    setBuilding(plan.id);
    setError(null);
    try {
      await buildKeptPlan(projectId, plan.id);
      reload();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBuilding(null);
    }
  };
  return (
    <section className="shell-card">
      <h2 className="shell-card__head">Plans</h2>
      <ul className="plans-card">
        {plans.map((plan) => (
          <li key={plan.id} className="plans-card__row">
            <span className="plans-card__what">
              <span className="plans-card__title" title={plan.title}>
                {plan.title}
              </span>
              {plan.stale && (
                <span
                  className="plans-card__note"
                  title="Open it to have Mayka check it against the app as it is now."
                >
                  Written before later work was merged
                </span>
              )}
            </span>
            <button className="shell-card__link" onClick={() => openPlan(plan.id)}>
              Open
            </button>
            <button
              className="shell-card__link"
              onClick={() => void build(plan)}
              disabled={building !== null}
              title="Its slices join the vision and Mayka builds them, a work order each."
            >
              {building === plan.id ? "Starting…" : "Build it"}
            </button>
          </li>
        ))}
      </ul>
      {error && <p className="banner banner--error">{error}</p>}
    </section>
  );
}
