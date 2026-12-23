import { useCallback, useEffect, useState } from "react";
import { listChats, TOP_LEVEL } from "../api/assistant";
import { listAttention } from "../api/attention";
import { getEnvironmentRequest } from "../api/environments";
import { listFeatures } from "../api/features";
import { listGroups } from "../api/groups";
import { listProjects } from "../api/projects";
import type { Feature } from "../api/types";
import { ORDER_STATE_LABEL } from "../views/chatActivity";
import { buildMap, EMPTY_MAP, type CallMap } from "./callMap";

const POLL_MS = 15000;

/**
 * The map for the call's picture, read while a call is on and kept fresh.
 * With `only`, the map of that one project: what a call from its chat shows.
 */
export function useCallMap(enabled: boolean, only?: string): { map: CallMap; reload: () => void } {
  const [map, setMap] = useState<CallMap>(EMPTY_MAP);
  // Read again at once, after the user settled something from the picture.
  const [asked, setAsked] = useState(0);
  const reload = useCallback(() => setAsked((n) => n + 1), []);
  useEffect(() => {
    if (!enabled) return;
    let stopped = false;
    let timer: number | undefined;
    const load = async () => {
      try {
        const [everyProject, groups, attention, chats] = await Promise.all([
          listProjects(),
          only ? Promise.resolve([]) : listGroups().catch(() => []),
          listAttention().catch(() => null),
          only ? Promise.resolve([]) : listChats(TOP_LEVEL).catch(() => []),
        ]);
        const projects = only
          ? everyProject.filter((project) => project.id === only)
          : everyProject;
        const lists = await Promise.all(
          projects.map((project) =>
            listFeatures(project.id)
              .then((features) => [project.id, features] as const)
              .catch(() => [project.id, [] as Feature[]] as const),
          ),
        );
        const waiting = await Promise.all(
          (attention?.items ?? [])
            .filter((item) => item.actionable)
            .map(async (item) => {
              // What is approved is said: the packages, and for whom.
              if (item.kind !== "environment_approval" || !item.environment_request_id) return item;
              const asked = await getEnvironmentRequest(item.environment_request_id).catch(
                () => null,
              );
              const packages = asked?.system_packages?.join(", ");
              return packages
                ? { ...item, detail: `Installs ${packages} for every agent. ${item.detail}` }
                : item;
            }),
        );
        if (stopped) return;
        setMap(
          buildMap(
            projects,
            groups,
            new Map(lists),
            attention?.running ?? [],
            waiting,
            chats,
            (feature) => ORDER_STATE_LABEL[feature.state],
          ),
        );
      } catch {
        // The last map stays: the server may be restarting.
      }
      if (!stopped) timer = window.setTimeout(() => void load(), POLL_MS);
    };
    void load();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [enabled, only, asked]);
  return { map: enabled ? map : EMPTY_MAP, reload };
}
