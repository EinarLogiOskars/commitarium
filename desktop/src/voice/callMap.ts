import type { AttentionItem, Feature, Project, RunningWorkOrder } from "../api/types";

// The call's map: what its picture draws around Mayka. Everything on it is
// a real thing. A project is a point with its work orders as a cloud around
// it; a workspace joins its projects with lines; a chat outside any project
// is a point alone. Each keeps its place from call to call, so the map grows
// with what is built and stays familiar.

/** How a work order shows: glowing, amber, plain, or dim. */
export type OrderLight = "running" | "waiting" | "open" | "done";

export interface MapOrder {
  id: string;
  title: string;
  light: OrderLight;
  /** Where it stands, in the app's words ("Building"). */
  step: string;
  /** What it waits for the user for, with what settles it. */
  wait?: MapWait;
}

/** What a work order waits for the user for, as the Inbox says it, and what
 * the calls that settle it need. */
export interface MapWait {
  kind: string;
  title: string;
  detail: string;
  run?: string;
  environment?: string;
  validation?: string;
}

/** A card of Mayka's that waits for the user's yes. */
export interface MapAsk {
  id: string;
  title: string;
  detail?: string;
  /** The project it acts on; none for one that belongs to no project. */
  project?: string;
  /** Not one a plain yes settles (a model to confirm, a newer proposal
   * replaced it): the app's own card does. */
  inApp?: boolean;
}

/** A question of Mayka's with its choices, not answered yet. */
export interface MapQuestion {
  message: string;
  id: string;
  text: string;
  options: string[];
  suggested: number;
}

/** A way to settle what a work order waits for, by one press. */
export type WaitHow = "merge" | "approve" | "decline" | "continue" | "again" | "recheck";

/** What the user does from the call's picture. */
export type CallDeed =
  | { do: "wait"; wait: MapWait; how: WaitHow }
  | { do: "card"; id: string; yes: boolean }
  /** Every open question of one message, answered together: she hears
   * them in one turn. */
  | { do: "answers"; message: string; answers: { question: string; option: number }[] };

/** Her cards a plain yes from the call's window does not settle: the app
 * asks or warns first, or goes somewhere after. */
export const CARD_IN_APP: ReadonlySet<string> = new Set([
  "create_app",
  "plan_project",
  "create_workspace",
  "delete_workspace",
  "set_homelab",
  "accept_brief",
  "apply_stack",
  "start_planning",
]);

/**
 * The presses that settle a wait, the one to offer first. A wait with none
 * (a question to answer, agents that cannot agree, work autopilot gave up
 * on) is talked through with Mayka, by voice.
 */
export function waitWays(wait: MapWait): { how: WaitHow; label: string }[] {
  switch (wait.kind) {
    case "merge_approval":
      return wait.run ? [{ how: "merge", label: "Merge" }] : [];
    case "environment_approval":
      return wait.environment
        ? [
            { how: "approve", label: "Approve" },
            { how: "decline", label: "Decline" },
          ]
        : [];
    case "environment_failed":
      return wait.environment ? [{ how: "approve", label: "Try again" }] : [];
    case "paused":
      return wait.run ? [{ how: "continue", label: "Continue" }] : [];
    case "blocker":
      return wait.run ? [{ how: "again", label: "Try again" }] : [];
    case "validation_failed":
      return wait.validation ? [{ how: "recheck", label: "Run the checks again" }] : [];
    default:
      return [];
  }
}

export interface MapProject {
  id: string;
  name: string;
  /** Its workspace (grp_…), if it is in one. */
  group?: string;
  /** The newest of its work orders, what runs or waits first. */
  orders: MapOrder[];
  /** How many more it has, older than those: a haze, not points. */
  older: number;
  /** A card of Mayka's for this project waits for the user's yes. */
  asked?: boolean;
}

export interface MapChat {
  id: string;
  running: boolean;
}

export interface CallMap {
  projects: MapProject[];
  groups: { id: string; name: string }[];
  chats: MapChat[];
  /** Her cards and questions that wait, where the picture settles them
   * itself (the call's own window). */
  asks?: MapAsk[];
  questions?: MapQuestion[];
}

export const EMPTY_MAP: CallMap = { projects: [], groups: [], chats: [] };

/** How many of a project's work orders show as points of their own. */
export const SHOWN_ORDERS = 40;
/** How many chats outside projects show. */
const SHOWN_CHATS = 24;

const RANK: Record<OrderLight, number> = { waiting: 0, running: 1, open: 2, done: 3 };

/** The map, from what the server tells of projects, their work and chats. */
export function buildMap(
  projects: Pick<Project, "id" | "name" | "group_id">[],
  groups: { id: string; name: string }[],
  features: ReadonlyMap<string, Feature[]>,
  running: Pick<RunningWorkOrder, "feature_id">[],
  waiting: Pick<
    AttentionItem,
    | "feature_id"
    | "kind"
    | "title"
    | "detail"
    | "run_id"
    | "environment_request_id"
    | "validation_job_id"
  >[],
  chats: { id: string; status: "idle" | "running"; archived?: boolean; used_at: string }[],
  step: (feature: Feature) => string,
): CallMap {
  const runs = new Set(running.map((order) => order.feature_id));
  const waits = new Map<string, MapWait>();
  for (const item of waiting) {
    if (waits.has(item.feature_id)) continue;
    waits.set(item.feature_id, {
      kind: item.kind,
      title: item.title,
      detail: item.detail,
      run: item.run_id,
      environment: item.environment_request_id,
      validation: item.validation_job_id,
    });
  }
  return {
    groups: groups.map(({ id, name }) => ({ id, name })),
    projects: projects.map((project) => {
      const orders = (features.get(project.id) ?? [])
        .filter((feature) => !feature.background && feature.state !== "cancelled")
        .map((feature) => {
          const light: OrderLight = waits.has(feature.id)
            ? "waiting"
            : runs.has(feature.id) || feature.session?.working
              ? "running"
              : feature.state === "completed"
                ? "done"
                : "open";
          return {
            order: {
              id: feature.id,
              title: feature.title,
              light,
              step: step(feature),
              wait: waits.get(feature.id),
            },
            at: feature.updated_at,
          };
        })
        .sort((a, b) => RANK[a.order.light] - RANK[b.order.light] || b.at.localeCompare(a.at))
        .map(({ order }) => order);
      return {
        id: project.id,
        name: project.name,
        group: project.group_id || undefined,
        orders: orders.slice(0, SHOWN_ORDERS),
        older: Math.max(0, orders.length - SHOWN_ORDERS),
      };
    }),
    chats: chats
      .filter((chat) => !chat.archived)
      .sort((a, b) => b.used_at.localeCompare(a.used_at))
      .slice(0, SHOWN_CHATS)
      .map((chat) => ({ id: chat.id, running: chat.status === "running" })),
  };
}

/** A number from 0 up to 1 that a name always gives. */
export function fraction(name: string): number {
  let hash = 2166136261;
  for (let i = 0; i < name.length; i++) {
    hash ^= name.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  // The last multiplications leave the high bits well mixed.
  hash ^= hash >>> 15;
  hash = Math.imul(hash, 2246822507);
  hash ^= hash >>> 13;
  return (hash >>> 0) / 4294967296;
}

/** A place on the globe: around it, and up from its middle, in radians. */
export interface Place {
  lon: number;
  lat: number;
}

type Vector = [number, number, number];
const vector = ({ lon, lat }: Place): Vector => [
  Math.cos(lat) * Math.sin(lon),
  Math.sin(lat),
  Math.cos(lat) * Math.cos(lon),
];
const placeOf = ([x, y, z]: Vector): Place => ({
  lon: Math.atan2(x, z),
  lat: Math.asin(Math.max(-1, Math.min(1, y))),
});
const anywhere = (name: string): Place => ({
  lon: fraction(name) * Math.PI * 2,
  // Kept off the poles, where the turning globe would hold a point still.
  lat: Math.asin(fraction(`${name}/up`) * 1.7 - 0.85),
});

/** How far apart, in radians, two points of the map are kept. */
const APART = { projects: 0.5, together: 0.3, chats: 0.22 };

/**
 * Where each project and chat sits. A name always gives the same place, so
 * the map does not reshuffle; a workspace's projects sit around one spot;
 * and points that would land on each other are pushed apart.
 */
export function placeMap(map: CallMap): {
  projects: Map<string, Place>;
  chats: Map<string, Place>;
} {
  const points: { id: string; group?: string; chat: boolean; at: Vector }[] = [];
  for (const project of [...map.projects].sort((a, b) => a.id.localeCompare(b.id))) {
    let place = anywhere(project.id);
    if (project.group) {
      const middle = anywhere(project.group);
      const turn = fraction(`${project.id}/turn`) * Math.PI * 2;
      const out = 0.2 + 0.14 * fraction(`${project.id}/out`);
      place = {
        lon: middle.lon + (out * Math.cos(turn)) / Math.cos(middle.lat),
        lat: Math.max(-1.3, Math.min(1.3, middle.lat + out * Math.sin(turn))),
      };
    }
    points.push({ id: project.id, group: project.group, chat: false, at: vector(place) });
  }
  for (const chat of [...map.chats].sort((a, b) => a.id.localeCompare(b.id)))
    points.push({ id: chat.id, chat: true, at: vector(anywhere(chat.id)) });
  for (let round = 0; round < 12; round++) {
    for (let i = 0; i < points.length; i++) {
      for (let j = i + 1; j < points.length; j++) {
        const a = points[i];
        const b = points[j];
        const least =
          a.chat || b.chat
            ? APART.chats
            : a.group && a.group === b.group
              ? APART.together
              : APART.projects;
        const dot = a.at[0] * b.at[0] + a.at[1] * b.at[1] + a.at[2] * b.at[2];
        const gap = Math.acos(Math.max(-1, Math.min(1, dot)));
        if (gap >= least) continue;
        // Apart along the line between them; two on one spot part sideways.
        let away: Vector = [b.at[0] - a.at[0], b.at[1] - a.at[1], b.at[2] - a.at[2]];
        if (gap < 1e-6) away = [a.at[2], 0, -a.at[0] || 1];
        const length = Math.hypot(...away) || 1;
        const push = (least - gap) / 2;
        for (const [point, sign] of [
          [a, -1],
          [b, 1],
        ] as const) {
          const moved: Vector = [
            point.at[0] + (away[0] / length) * push * sign,
            point.at[1] + (away[1] / length) * push * sign,
            point.at[2] + (away[2] / length) * push * sign,
          ];
          const size = Math.hypot(...moved) || 1;
          point.at = [moved[0] / size, moved[1] / size, moved[2] / size];
        }
      }
    }
  }
  const projects = new Map<string, Place>();
  const chats = new Map<string, Place>();
  for (const point of points) (point.chat ? chats : projects).set(point.id, placeOf(point.at));
  return { projects, chats };
}

/** Where a work order sits from its project's point: across and up, in radians. */
export function orderOffset(id: string): { across: number; up: number } {
  const turn = fraction(id) * Math.PI * 2;
  const out = 0.05 + 0.13 * Math.sqrt(fraction(`${id}/out`));
  return { across: out * Math.cos(turn), up: out * Math.sin(turn) };
}

/** The project the call's picture turns to, and whether it goes inside. */
export interface CallFocus {
  project: string;
  /** "mention": she names it. "work": she reads from it or acts in it. */
  mode: "mention" | "work";
}

/** The project named last in the text, by its name or its id. */
function namedLast(text: string, projects: { id: string; name: string }[]): string | null {
  const lower = text.toLowerCase();
  let found: string | null = null;
  let where = -1;
  let long = 0;
  for (const project of projects) {
    const name = project.name.trim().toLowerCase();
    let at = lower.lastIndexOf(project.id.toLowerCase());
    if (name.length >= 3) {
      // The whole name, not part of a longer word.
      for (
        let from = lower.lastIndexOf(name);
        from >= 0;
        from = lower.lastIndexOf(name, from - 1)
      ) {
        const before = lower[from - 1];
        const after = lower[from + name.length];
        const edge = (letter: string | undefined) => !letter || !/[\p{L}\p{N}]/u.test(letter);
        if (edge(before) && edge(after)) {
          at = Math.max(at, from);
          break;
        }
        if (from === 0) break;
      }
    }
    // "Shop admin" over "Shop", where both start at the same place.
    if (at > where || (at === where && at >= 0 && name.length > long)) {
      where = at;
      long = name.length;
      found = project.id;
    }
  }
  return found;
}

/**
 * What the picture shows of a project while she works or speaks: inside the
 * one her step names; otherwise the one she chose for this reply (its id or
 * its name), opened when she asked for that. Her words alone turn nothing:
 * most replies name some project in passing.
 */
export function callFocus(
  projects: { id: string; name: string }[],
  working: string,
  show: string,
  inside: boolean,
): CallFocus | null {
  const worked = working ? namedLast(working, projects) : null;
  if (worked) return { project: worked, mode: "work" };
  const chosen = show ? namedLast(show, projects) : null;
  return chosen ? { project: chosen, mode: inside ? "work" : "mention" } : null;
}

/** The projects her words name, to light where they are, in map order. */
export function callNamed(projects: { id: string; name: string }[], saying: string): string[] {
  if (!saying) return [];
  return projects.filter((project) => namedLast(saying, [project]) !== null).map((p) => p.id);
}
