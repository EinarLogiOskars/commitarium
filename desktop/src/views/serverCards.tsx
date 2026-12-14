import { useEffect, useState } from "react";
import {
  approveAssistantAction,
  dismissAssistantAction,
  type AssistantAction,
  type ChatTarget,
  type Conversation,
} from "../api/assistant";
import { isGroupScope } from "../api/groups";
import { connectedServer } from "../connection";
import { publishing, type Access, type PublishedApp, type PublishingOverview } from "../ipc";
import { hostOf } from "./DeployCard";
import { HomelabWarning, moveBackFirst, onTailscaleNow, StrandedWarning } from "./homelabSwitch";
import { connectWhenHomelabReady } from "./ServerSection";

// Mayka's cards that change the server (MULTI_DOMAIN_PLAN.md, M5): setting
// it up, deploying, and the apps page. The server's host applies each once
// the user approves it, with no window open (THIN_CLIENT_PLAN.md, T1), and
// what it answered is the card's result, which Mayka reads. A card the user
// asked for outright is applied at once by the server itself. This app only
// asks, and does what needs this computer: finding its way back to the
// server when Homelab turns off. Nothing here takes a login or a password;
// those stay in Settings and at the user's providers.

/** The conversation outside any project. */
const TOP_LEVEL = "commitarium";

export const SERVER_CARDS = new Set<AssistantAction["type"]>([
  "add_domain",
  "install_authentik",
  "set_app_access",
  "set_homelab",
  "deploy_app",
  "set_apps_page",
  "list_on_apps_page",
]);

const ACCESS_WORDS: Record<Access, string> = {
  public: "open to anyone",
  private: "need its password",
  company: "open with company sign-in",
};

/** The question on an apps page card, by who may open it, and at which
 * domain when it names one. */
export function appsPageQuestion(how: string | undefined, domain?: string): string {
  const page = domain ? `the apps page at ${domain}` : "the apps page";
  switch (how) {
    case "off":
      return `Turn ${page} off?`;
    case "public":
      return `Turn on ${page}, open to anyone?`;
    case "company":
      return `Turn on ${page}, behind company sign-in?`;
    default:
      return `Turn on ${page}, behind its password?`;
  }
}

type CardAction = Pick<
  AssistantAction,
  "type" | "how" | "domain" | "name" | "aliases" | "app" | "groups"
>;

/** What a deploy_app card changes about an app already at an address: the
 * main address it moves from, and the addresses that stop working. */
export function deployChange(
  action: Pick<AssistantAction, "domain" | "name" | "aliases">,
  app: PublishedApp | undefined,
): { from: string | null; dropped: string[] } {
  if (!app || !action.domain || !app.domain) return { from: null, dropped: [] };
  const main = hostOf({ domain: action.domain, name: action.name ?? "" });
  const kept = new Set([main, ...(action.aliases ?? []).map(hostOf)]);
  const was = [hostOf(app), ...app.aliases.map(hostOf)];
  return {
    from: hostOf(app) === main ? null : hostOf(app),
    dropped: was.filter((address) => !kept.has(address)),
  };
}

/** A card's question and its button, in plain words. installed says
 * authentik already runs on the server; app is the project's deployed app,
 * for a deploy_app card. */
export function serverCardQuestion(
  action: CardAction,
  installed = false,
  app?: PublishedApp,
): [string, string] {
  switch (action.type) {
    case "deploy_app": {
      if (!action.domain) return ["Deploy the latest version, so visitors see it?", "Deploy"];
      const { from, dropped } = deployChange(action, app);
      const moving = from ? ` This moves it from ${from}.` : "";
      const gone = dropped.filter((address) => address !== from);
      const stops = gone.length
        ? ` ${gone.join(" and ")} stop${gone.length > 1 ? "" : "s"} working.`
        : "";
      return [`Deploy the latest version at ${deployAddress(action)}?${moving}${stops}`, "Deploy"];
    }
    case "set_apps_page":
      return [
        appsPageQuestion(action.how, action.domain),
        action.how === "off" ? "Turn off" : "Turn on",
      ];
    case "list_on_apps_page":
      return action.how === "hide"
        ? ["Hide this app on the apps page?", "Hide it"]
        : ["List this app on the apps page?", "List it"];
    case "add_domain":
      return [
        `Add ${action.domain} to your server, with ${
          action.how === "each_name" ? "a DNS record for each address" : "one wildcard DNS record"
        }?`,
        "Add domain",
      ];
    case "install_authentik":
      return installed
        ? [
            `Let ${action.domain || "your first domain"} sign people in with this server's authentik?`,
            "Connect",
          ]
        : [
            `Set up authentik on your server${action.domain ? ` for ${action.domain}` : ""}? It takes a few minutes.`,
            "Set up authentik",
          ];
    case "set_app_access": {
      const app = action.app || "this app";
      const groups = action.groups ?? [];
      const who =
        action.how === "company"
          ? `open with company sign-in, for ${groups.length ? groups.join(", ") : "anyone at the company"}`
          : ACCESS_WORDS[(action.how as Access) ?? "private"];
      return [`Make ${app} ${who}?`, "Change"];
    }
    case "set_homelab":
      return action.how === "off"
        ? ["Turn off Homelab?", "Turn off"]
        : ["Turn on Homelab?", "Turn on"];
    default:
      return ["", ""];
  }
}

/** The address a deploy_app card proposes, with its extra addresses. */
export function deployAddress(action: Pick<AssistantAction, "domain" | "name" | "aliases">) {
  return [{ domain: action.domain ?? "", name: action.name ?? "" }, ...(action.aliases ?? [])]
    .map(hostOf)
    .join(" and ");
}

/** In a workspace's chat, the project a card acts on. */
export function ProjectPill({ name }: { name?: string }) {
  if (!name) return null;
  return (
    <span className="pill assistant-action__project" title="The project it acts on">
      {name}
    </span>
  );
}

/** The project a server card acts on: the one it names, as a workspace's
 * chat's cards do, else the project whose chat it is in; null outside any. */
export function cardProject(
  scope: string,
  action: Pick<AssistantAction, "project_id">,
): string | null {
  if (action.project_id) return action.project_id;
  return scope === TOP_LEVEL || isGroupScope(scope) ? null : scope;
}

/**
 * A server card while it waits for the user: its question, Homelab's
 * warning when it switches Homelab, and its button, which hands it to the
 * server's host.
 */
export function ServerCard({
  scope,
  action,
  held,
  project: projectName,
  onChanged,
}: {
  scope: ChatTarget;
  action: AssistantAction;
  held?: string;
  /** In a workspace's chat, the name of the project the card names. */
  project?: string;
  onChanged: (conversation: Conversation) => void;
}) {
  const [overview, setOverview] = useState<PublishingOverview | null>(null);
  const [busy, setBusy] = useState<null | "apply" | "dismiss">(null);
  const [error, setError] = useState<string | null>(null);
  // Turning Homelab off would cut this computer off: the way back it tried.
  const [stranded, setStranded] = useState<{ tried: string | null } | null>(null);
  // Turned off anyway: this computer can no longer reach the server.
  const [lost, setLost] = useState(false);
  // On this computer there is no server to read: the host answers what
  // needs one.
  const server = connectedServer() !== null;
  useEffect(() => {
    if (!server) return;
    let live = true;
    void publishing()
      .then((found) => live && setOverview(found))
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, [server]);

  // A chat outside any project has no app of its own; a workspace's chat
  // acts on the project its card names.
  const project = cardProject(typeof scope === "string" ? scope : scope.scope, action);
  const app = overview?.apps.find((found) => found.project_id === project);
  const [question, label] = serverCardQuestion(action, overview?.authentik.installed ?? false, app);
  // A server card never deletes a workspace, so it answers the chat.
  const approve = () =>
    approveAssistantAction(scope, action.id, {}).then((answer) => answer as Conversation);

  const apply = async (anyway = false) => {
    setBusy("apply");
    setError(null);
    try {
      if (
        action.type === "set_homelab" &&
        action.how !== "on" &&
        overview &&
        onTailscaleNow(overview)
      ) {
        if (anyway) {
          // This computer reaches the server through Tailscale, which this
          // turns off: once the host applies it, the server is out of reach.
          onChanged(await approve());
          setLost(true);
          return;
        }
        const stuck = await moveBackFirst();
        if (stuck) {
          setStranded(stuck);
          return;
        }
        // This window now reaches the server elsewhere: it shows it from
        // there, as on a switch.
        await approve();
        window.location.reload();
        return;
      }
      onChanged(await approve());
      if (action.type === "set_homelab" && action.how === "on") connectWhenHomelabReady();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(null);
    }
  };

  const dismiss = () => {
    setBusy("dismiss");
    void dismissAssistantAction(scope, action.id)
      .then(onChanged)
      .catch((e) => setError(String(e)))
      .finally(() => setBusy(null));
  };

  if (lost) {
    return (
      <div className="assistant-action assistant-action--proposed" role="alert">
        <p className="assistant-action__desc">
          <strong>Homelab is off, and this computer can no longer reach the server.</strong> To
          connect again, on the same network as the server, run{" "}
          <code>sudo commitarium-host pair</code> on it and paste the line it prints into
          Commitarium, under Connect a server.
        </p>
      </div>
    );
  }
  const homelab = action.type === "set_homelab" && overview !== null;
  return (
    <div
      className={`assistant-action assistant-action--proposed ${held ? "assistant-action--held" : ""}`}
      title={`Why: ${action.reason}`}
    >
      <p className="assistant-action__desc">
        <ProjectPill name={projectName} />
        {homelab ? null : question}
      </p>
      {homelab && !stranded && (
        <p className="assistant-action__desc">
          <HomelabWarning
            on={action.how === "off"}
            apps={overview.apps.length}
            onTailscale={onTailscaleNow(overview)}
          />
        </p>
      )}
      {stranded && (
        <p className="assistant-action__desc">
          <StrandedWarning tried={stranded.tried} />
        </p>
      )}
      {action.type === "add_domain" && (
        <p className="muted assistant-action__desc">
          Its DNS record goes in at your DNS provider first; Commitarium checks it now.
        </p>
      )}
      {action.left_for_user && action.left_reason && (
        <p className="muted assistant-action__left">{action.left_reason}</p>
      )}
      {error && <div className="banner banner--error">{error}</div>}
      {held && <p className="muted assistant-action__held">{held}</p>}
      <div className="row" hidden={!!held}>
        <button
          className="primary"
          onClick={() => void apply(stranded !== null)}
          disabled={busy !== null || (server && action.type === "set_homelab" && !overview)}
        >
          {busy === "apply" ? "Applying…" : stranded ? "Turn off anyway" : label}
        </button>
        <button className="ghost" onClick={dismiss} disabled={busy !== null}>
          Not now
        </button>
      </div>
    </div>
  );
}
