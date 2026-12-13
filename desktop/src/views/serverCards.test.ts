import { describe, expect, it } from "vitest";
import { cardProject, deployAddress, deployChange, serverCardQuestion } from "./serverCards";
import type { AssistantAction } from "../api/assistant";
import type { PublishedApp } from "../ipc";

const app = (project_id: string, domain: string, name: string, more: Partial<PublishedApp> = {}) =>
  ({
    project_id,
    domain,
    name,
    access: "public",
    url: "",
    urls: [],
    www: true,
    aliases: [],
    live: true,
    groups: [],
    listed: true,
    record_problem: null,
    ...more,
  }) as PublishedApp;

describe("serverCardQuestion", () => {
  it("asks each card's change in plain words", () => {
    expect(serverCardQuestion({ type: "add_domain", domain: "commitarium.com", how: "" })).toEqual([
      "Add commitarium.com to your server, with one wildcard DNS record?",
      "Add domain",
    ]);
    expect(serverCardQuestion({ type: "install_authentik", domain: "b.com" }, true)).toEqual([
      "Let b.com sign people in with this server's authentik?",
      "Connect",
    ]);
    expect(serverCardQuestion({ type: "install_authentik" })[1]).toBe("Set up authentik");
    expect(
      serverCardQuestion({
        type: "set_app_access",
        how: "company",
        app: "notes.a.is",
        groups: ["sales"],
      })[0],
    ).toBe("Make notes.a.is open with company sign-in, for sales?");
    expect(serverCardQuestion({ type: "set_app_access", how: "private" })[0]).toBe(
      "Make this app need its password?",
    );
    expect(serverCardQuestion({ type: "set_homelab", how: "off" })).toEqual([
      "Turn off Homelab?",
      "Turn off",
    ]);
  });
});

describe("deployAddress", () => {
  it("names the main address and the extra ones", () => {
    expect(
      deployAddress({
        domain: "einarlogi.is",
        name: "",
        aliases: [{ domain: "einarlogi.com", name: "" }],
      }),
    ).toBe("einarlogi.is and einarlogi.com");
  });
});

const card = (more: Partial<AssistantAction>) =>
  ({ id: "a1", type: "deploy_app", asked: true, ...more }) as AssistantAction;

describe("a deploy that moves an app", () => {
  const hello = app("p1", "t1.einarlogi.is", "");

  it("says it moves", () => {
    const moved = card({ domain: "t1.einarlogi.com", name: "hello" });
    expect(deployChange(moved, hello)).toEqual({
      from: "t1.einarlogi.is",
      dropped: ["t1.einarlogi.is"],
    });
    expect(serverCardQuestion(moved, false, hello)[0]).toBe(
      "Deploy the latest version at hello.t1.einarlogi.com? This moves it from t1.einarlogi.is.",
    );
  });

  it("keeps the main address when one is added", () => {
    const added = card({
      domain: "t1.einarlogi.is",
      name: "",
      aliases: [{ domain: "t1.einarlogi.com", name: "hello" }],
    });
    expect(deployChange(added, hello)).toEqual({ from: null, dropped: [] });
  });

  it("names an extra address that would stop working", () => {
    const withAlias = app("p1", "t1.einarlogi.is", "", {
      aliases: [{ domain: "t1.einarlogi.com", name: "hello", url: "" }],
    });
    const dropping = card({ domain: "t1.einarlogi.is", name: "" });
    expect(serverCardQuestion(dropping, false, withAlias)[0]).toBe(
      "Deploy the latest version at t1.einarlogi.is? hello.t1.einarlogi.com stops working.",
    );
  });
});

describe("cardProject", () => {
  it("acts on the project a workspace's card names", () => {
    expect(cardProject("grp_team", { project_id: "prj_api" })).toBe("prj_api");
  });
  it("acts on no project for a workspace's card that names none", () => {
    expect(cardProject("grp_team", {})).toBeNull();
  });
  it("acts on the project whose chat it is in, and none at the top", () => {
    expect(cardProject("prj_shop", {})).toBe("prj_shop");
    expect(cardProject("commitarium", {})).toBeNull();
  });
});
