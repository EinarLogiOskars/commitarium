import { describe, expect, it } from "vitest";
import {
  API_VERSION,
  clientHeader,
  compatProblem,
  SERVER_UPDATE_WAIT_MS,
  serverUpdateSettled,
} from "./compat";

const answer = { version: "0.18.0", api_version: API_VERSION };

describe("clientHeader", () => {
  it("names the app, its API and that it is the desktop", () => {
    expect(clientHeader("0.18.0")).toBe(`0.18.0; api=${API_VERSION}; kind=desktop`);
  });
});

describe("compatProblem", () => {
  it("says nothing when the server says the app is fine", () => {
    expect(compatProblem({ ...answer, client: "ok", message: "" })).toBeNull();
  });

  it("passes on the server's words for which side to update", () => {
    expect(compatProblem({ ...answer, client: "update_app", message: "Update the app." })).toEqual({
      update: "app",
      message: "Update the app.",
    });
    expect(
      compatProblem({ ...answer, client: "update_server", message: "Update the server." }),
    ).toEqual({ update: "server", message: "Update the server." });
  });

  it("has its own words when the server sends none", () => {
    expect(compatProblem({ ...answer, client: "update_app" })?.message).toMatch(/Update the app/);
    expect(compatProblem({ ...answer, client: "update_server", message: " " })?.message).toMatch(
      /Update the server/,
    );
  });

  it("asks for a server update when an older server does not judge the app", () => {
    expect(compatProblem({ version: "0.17.0", api_version: API_VERSION - 1 })).toEqual({
      update: "server",
      message: expect.stringMatching(/Update the server/),
    });
    expect(compatProblem(answer)).toBeNull();
  });
});

describe("serverUpdateSettled", () => {
  const started = { version: "0.18.0", at: 1_000 };

  it("waits while the server still runs the version it updated from", () => {
    expect(serverUpdateSettled(started, "0.18.0", 2_000)).toBe(false);
  });

  it("is over once the server runs another version, even an older one", () => {
    expect(serverUpdateSettled(started, "0.18.1", 2_000)).toBe(true);
    expect(serverUpdateSettled(started, "0.17.0", 2_000)).toBe(true);
  });

  it("gives up waiting after a few minutes", () => {
    expect(serverUpdateSettled(started, "0.18.0", 1_000 + SERVER_UPDATE_WAIT_MS)).toBe(true);
    expect(serverUpdateSettled({ version: null, at: 0 }, "0.18.0", 1)).toBe(false);
  });
});
