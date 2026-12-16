import { useContext, useState } from "react";
import { splitAttached } from "../api/attachments";
import { AttachmentChips, AttachmentOwner, SentAttachments, useAttachments } from "./Attachments";
import { ComposerBox } from "./Composer";
import { pauseRun, queueIntervention, reopenRun, resumeRun } from "../api/runs";
import { ApiError } from "../api/client";
import { RecoveryPanel } from "./RecoveryPanel";
import { AgentLogin } from "./AgentLogin";
import { UsageLimitBanner } from "./UsageLimitBanner";
import { RetryingBanner } from "./RetryingBanner";
import { agentName, useAgents } from "./useAgents";
import { useModelName } from "./useModelName";
import { usePhone } from "../usePhone";
import type { Intervention, InterventionTargetRole, Run } from "../api/types";

// The single, always-present intervention surface. It reflects the true run
// state machine — running / pausing / paused-and-waiting / terminal — because a
// pause only takes effect at the next safe agent boundary: `paused` can be true
// while `status` is still "running" (the current turn is finishing).
//
// Talking ≠ continuing. Sending a message arms the pause and queues it; the
// coordinator delivers it at the next safe boundary and the answer streams into
// the phase view below. The run stays paused afterward so the user can keep
// talking; "Continue workflow" (resume) is a separate action and is refused
// while an intervention is still being handled.
// The phase's advance/checkpoint action (e.g. "Send plan to reviewer"), rendered
// as the dock's primary CTA. Provided only when it's the user's turn.
export interface AdvanceAction {
  label: string;
  onClick: () => void;
  busy?: boolean;
}

export function InterveneBar({
  run,
  onChanged,
  action,
  suppressRecover = false,
}: {
  run: Run;
  onChanged: () => void;
  action?: AdvanceAction;
  // Hide the generic blocker "Re-check" action — used when the blocker is
  // actually an environment/package request handled by its own panel.
  suppressRecover?: boolean;
}) {
  // A phone has no room for the switch inside the composer: it sits above.
  const phone = usePhone();
  const [agent, setAgent] = useState<InterventionTargetRole>("lead");
  const [text, setText] = useState("");
  const owner = useContext(AttachmentOwner);
  const attachments = useAttachments(owner);
  const hasMessage = !!text.trim() || attachments.items.length > 0;
  const [busy, setBusy] = useState<null | "send" | "control">(null);
  const [error, setError] = useState<string | null>(null);
  const agents = useAgents();

  const modelName = useModelName();
  const paused = run.paused === true;
  const pausing = paused && run.status === "running";
  const pausedWaiting = paused && run.status === "waiting_for_user";
  const running = !paused && run.status === "running";
  // A recovery blocker: the coordinator couldn't confirm the last agent turn's
  // state. Re-check reconciles the durable attempt without a new agent.
  const blocked =
    !suppressRecover && !paused && run.status === "waiting_for_user" && run.wait_kind === "blocker";
  // Waiting on an agent's login: the login banner is the one action needed,
  // and the run continues by itself once the agent is connected.
  const loginWait = blocked && run.login_required != null;
  // Waiting on an agent's usage limit: it continues by itself at the reset.
  const limitWait = blocked && !loginWait && run.usage_limit != null;
  // An interrupted turn waiting for its automatic retry.
  const retryWait = blocked && !loginWait && !limitWait && run.retrying != null;

  // Prefer the backend's authoritative target list; fall back to the sessions.
  const targets = run.intervention_targets;
  const reviewerAvailable = targets
    ? targets.some((t) => t.role === "reviewer")
    : run.sessions.some((s) => s.role === "reviewer");

  const iv = run.intervention;
  // Delivery in flight — no new message and no continue until it is answered.
  const delivering = iv != null && iv.status !== "answered";
  const answered = iv != null && iv.status === "answered";
  // An answered intervention that has NOT been consumed by resume yet still
  // gates Continue workflow according to its effect (see coordinator-api.md):
  // guidance is consumable now, clarification needs another message, and safe
  // replanning is not wired up yet.
  const pendingEffect = answered && !iv?.resolved_at ? iv?.effect : undefined;
  const clarification = pendingEffect === "clarification_required";
  const replanning = pendingEffect === "replanning_required";
  // Continue is blocked only while a delivery is in flight or the agent needs
  // another exchange. A replanning answer no longer blocks: Continue workflow is
  // the action that admits the revised plan (resume returns 202 and re-plans).
  const continueBlocked = delivering || clarification;

  const send = async () => {
    if (!hasMessage || delivering) return;
    setBusy("send");
    setError(null);
    try {
      const names = await attachments.upload();
      await queueIntervention(run.id, agent, text.trim(), crypto.randomUUID(), names);
      setText("");
      attachments.clear();
      onChanged();
    } catch (e) {
      setError(sendError(e));
    } finally {
      setBusy(null);
    }
  };

  const control = async (fn: (id: string, key: string) => Promise<Run>) => {
    setBusy("control");
    setError(null);
    try {
      await fn(run.id, crypto.randomUUID());
      onChanged();
    } catch (e) {
      setError(controlError(e));
    } finally {
      setBusy(null);
    }
  };

  const stateLabel = pausing
    ? "Finishing the current agent step…"
    : pausedWaiting
      ? "Paused — the agents are at rest."
      : running
        ? "Agents are working."
        : "Waiting for you.";

  // Sending a message already arms the pause, so there's no separate pause
  // button while agents work: the composer's own button pauses (empty) or
  // pauses-and-sends (with text). The right-hand button only carries the
  // "proceed" actions — the phase advance CTA, or resume after a pause.
  const submitLabel =
    busy === "send"
      ? "Sending…"
      : busy === "control"
        ? "…"
        : running
          ? hasMessage
            ? "Pause & send"
            : "Pause"
          : "Send";
  const submit = () => {
    if (hasMessage) void send();
    else if (running) void control(pauseRun);
  };

  // An ended run takes no messages. A failed one can be reopened at its last
  // turn (ADR-017); its conversations, branch, and plan are all still there.
  if (run.status === "failed" || run.status === "stopped") {
    return (
      <div className="intervene">
        <div className="intervene__row">
          <span className="intervene__state intervene__state--paused">
            {run.status === "failed" ? "This run failed." : "This run was stopped."}
          </span>
          <span className="intervene__actions">
            {run.status === "failed" && (
              <button
                className="primary"
                onClick={() => void control((id) => reopenRun(id))}
                disabled={busy != null}
              >
                {busy === "control" ? "Reopening…" : "Reopen"}
              </button>
            )}
          </span>
        </div>
        {run.reason && <p className="muted intervene__hint">{run.reason}</p>}
        {error && <div className="banner banner--error">{error}</div>}
        {run.status === "failed" && (
          <p className="muted intervene__hint">
            Reopening pauses the work order at its last turn. Then continue to retry that turn, or
            message an agent first.
          </p>
        )}
      </div>
    );
  }

  // Which agent a message goes to. A work order without a reviewer has only
  // the lead to message.
  const who = (
    <>
      {run.steps?.reviewer !== false && (
        <div className="seg">
          <button
            className={`seg__opt ${agent === "lead" ? "seg__opt--on" : ""}`}
            onClick={() => setAgent("lead")}
            disabled={busy != null}
          >
            Lead
          </button>
          <button
            className={`seg__opt ${agent === "reviewer" ? "seg__opt--on" : ""}`}
            onClick={() => setAgent("reviewer")}
            disabled={busy != null || !reviewerAvailable}
            title={reviewerAvailable ? undefined : "The reviewer has not joined this run yet"}
          >
            Reviewer
          </button>
        </div>
      )}
    </>
  );
  return (
    <div className="intervene">
      <div className="intervene__row">
        <span
          className={`intervene__state intervene__state--${pausing ? "pausing" : paused ? "paused" : "run"}`}
        >
          {(pausing || delivering || busy != null) && <span className="spinner" aria-hidden />}
          {stateLabel}
        </span>
        <span className="intervene__actions">
          {pausedWaiting ? (
            <button
              className="primary"
              onClick={() => void control(resumeRun)}
              disabled={busy != null || continueBlocked}
              title={continueTitle(delivering, clarification)}
            >
              Continue workflow
            </button>
          ) : pausing ? (
            <button
              className="ghost"
              onClick={() => void control(resumeRun)}
              disabled={busy != null}
            >
              Cancel pause
            </button>
          ) : action && !blocked ? (
            <button
              className="primary"
              onClick={action.onClick}
              disabled={busy != null || action.busy}
            >
              {action.busy ? "Working…" : action.label}
            </button>
          ) : null}
        </span>
      </div>

      {error && <div className="banner banner--error">{error}</div>}

      {loginWait && run.login_required && (
        <div className="wait-banner wait-banner--warn wait-banner--login">
          <span className="wait-banner__kind">
            {agentName(agents, run.login_required.agent)} needs you to sign in again
          </span>
          <span>
            The {run.login_required.role} can't go on until it works again. The work order continues
            by itself once you sign in.
          </span>
          <AgentLogin
            agentId={run.login_required.agent}
            agentName={agentName(agents, run.login_required.agent)}
          />
        </div>
      )}

      {limitWait && run.usage_limit && (
        <UsageLimitBanner
          run={run}
          agentLabel={agentName(agents, run.usage_limit.agent)}
          onChanged={onChanged}
        />
      )}

      {retryWait && <RetryingBanner run={run} onChanged={onChanged} />}

      {blocked && !loginWait && !limitWait && !retryWait && (
        <RecoveryPanel run={run} onChanged={onChanged} />
      )}

      {iv && !iv.resolved_at && (
        <div className={`intervene__queued ${answered ? "intervene__queued--done" : ""}`}>
          <span className="intervene__queued-badge">{queueLabel(iv)}</span>
          <span className="intervene__queued-to">to {iv.target}</span>
          <span className="msg__text">
            {splitAttached(iv.message).text}
            <SentAttachments owner={owner} names={splitAttached(iv.message).names} />
          </span>
        </div>
      )}
      {pendingEffect && <EffectNote effect={pendingEffect} />}

      {attachments.problem && <p className="note composer__problem">{attachments.problem}</p>}
      <AttachmentChips
        items={attachments.items}
        onRemove={attachments.remove}
        disabled={busy != null}
      />
      {phone && run.steps?.reviewer !== false && <div className="intervene__who">{who}</div>}
      <div
        className={`intervene__composer${attachments.dragging ? " composer--drop" : ""}`}
        {...attachments.dropProps}
      >
        <ComposerBox
          placeholder={
            run.agent_models?.[agent] && !phone
              ? `Message the ${agent} (${modelName(run.agent_models[agent])})…`
              : `Message the ${agent}…`
          }
          value={text}
          onChange={setText}
          onPaste={attachments.onPaste}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              void send();
            }
          }}
          disabled={busy != null || delivering}
          onFiles={attachments.add}
          filesDisabled={busy != null || delivering || !owner}
          leading={phone ? undefined : who}
          onSubmit={submit}
          submitDisabled={busy != null || delivering || (!hasMessage && !running)}
          submitLabel={
            running && !hasMessage ? `${submitLabel}: stops at the next safe boundary` : submitLabel
          }
          submitIcon={running && !hasMessage ? "pause" : "send"}
        />
      </div>
      <p className="muted intervene__hint">
        {delivering
          ? "Your message is being delivered at the next safe boundary; the agent's reply appears below. The run stays paused."
          : clarification
            ? "The agent needs more from you — send another message above to continue."
            : replanning
              ? "This changed the accepted scope. Continue workflow starts a revised plan — the lead proposes again on a new version."
              : pendingEffect === "guidance_applied"
                ? "The agent replied above. Continue workflow applies your guidance and proceeds."
                : running
                  ? "Type to message an agent — it pauses at the next safe boundary and stays paused so you can keep talking. Or Pause to just halt."
                  : "The agents are at rest. Send a message to talk (the run stays paused)."}
      </p>
    </div>
  );
}

function EffectNote({ effect }: { effect: NonNullable<Intervention["effect"]> }) {
  const copy: Record<typeof effect, { label: string; text: string; tone: string }> = {
    guidance_applied: {
      label: "Guidance applied",
      text: "The agent will honor this without changing the accepted goal or plan.",
      tone: "ok",
    },
    clarification_required: {
      label: "Needs another exchange",
      text: "The agent needs more from you — send another message to continue.",
      tone: "warn",
    },
    replanning_required: {
      label: "Replanning required",
      text: "This changes the accepted scope. Continue workflow starts a revised plan (a new version); the lead will propose again.",
      tone: "warn",
    },
  };
  const c = copy[effect];
  return (
    <div className={`wait-banner wait-banner--${c.tone}`}>
      <span className="wait-banner__kind">{c.label}</span>
      <span className="wait-banner__reason">{c.text}</span>
    </div>
  );
}

function queueLabel(iv: Intervention): string {
  switch (iv.status) {
    case "waiting_for_boundary":
      return "Queued — finishing current step";
    case "queued":
      return "Queued — ready to deliver";
    case "being_answered":
      return "Agent answering…";
    case "answered":
      return "Answered";
    default:
      return "Queued";
  }
}

function sendError(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.code) {
      case "intervention_in_progress":
        return "A message is already being handled — wait for the reply.";
      case "intervention_target_unavailable":
        return "That agent isn't available to message right now.";
      case "intervention_not_allowed":
        return "This run has ended, so it can't take a message.";
      default:
        return `${e.message} (${e.code})`;
    }
  }
  return String(e);
}

function controlError(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.code) {
      case "intervention_pending":
        return "Wait for the agent to answer before continuing.";
      case "intervention_clarification_required":
        return "The agent needs another exchange — send a message before continuing.";
      case "intervention_replanning_required":
        return "Couldn't safely start replanning — the branch, checkout, PR, or prior plan couldn't be confirmed. The run stays paused.";
      case "replanning_unavailable":
        return "Replanning is temporarily unavailable (checkout or Forgejo). Try Continue workflow again shortly.";
      default:
        return `${e.message} (${e.code})`;
    }
  }
  return String(e);
}

function continueTitle(delivering: boolean, clarification: boolean): string | undefined {
  if (delivering) return "Wait for the agent to answer before continuing";
  if (clarification) return "Send another message to the agent to continue";
  return undefined;
}
