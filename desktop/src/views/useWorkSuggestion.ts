import { useEffect, useState } from "react";
import { getWorkSuggestion } from "../api/agents";
import type { WorkChoice } from "./workChoice";

/** The coordinator's suggestion for a form, once (ADR-027): undefined while
 * it loads, null when no agent can take the work. */
export function useWorkSuggestion(): WorkChoice | null | undefined {
  const [suggestion, setSuggestion] = useState<WorkChoice | null | undefined>(undefined);
  useEffect(() => {
    let active = true;
    getWorkSuggestion()
      .then(
        ({ agent_providers, agent_models }) =>
          active && setSuggestion({ agent_providers, agent_models }),
      )
      .catch(() => active && setSuggestion(null));
    return () => {
      active = false;
    };
  }, []);
  return suggestion;
}
