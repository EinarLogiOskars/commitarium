import { useEffect, useState } from "react";
import { getWorkSuggestion } from "../api/agents";
import { ApiError } from "../api/client";
import type { WorkChoice } from "./workChoice";

/** The coordinator's suggestion for a form, once (ADR-027): undefined while
 * it loads or when it could not be read (the user still picks by hand), null
 * when no agent can take the work. */
export function useWorkSuggestion(): WorkChoice | null | undefined {
  const [suggestion, setSuggestion] = useState<WorkChoice | null | undefined>(undefined);
  useEffect(() => {
    let active = true;
    getWorkSuggestion()
      .then(
        ({ agent_providers, agent_models }) =>
          active && setSuggestion({ agent_providers, agent_models }),
      )
      .catch((e: unknown) => {
        if (active && e instanceof ApiError && e.code === "no_agent_available") setSuggestion(null);
      });
    return () => {
      active = false;
    };
  }, []);
  return suggestion;
}
