import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tauri-apps/plugin-http", () => ({ fetch: vi.fn() }));

import { setServer } from "../connection";
import { isReconnecting, readAgain } from "./client";

const answer = (status: number, body = "") => new Response(body || null, { status });

describe("readAgain", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    setServer("100.100.1.1:7443");
  });
  afterEach(() => {
    vi.useRealTimers();
    setServer(null);
  });

  it("waits out a server that does not answer yet, showing it reconnects", async () => {
    const send = vi
      .fn()
      .mockRejectedValueOnce(new TypeError("connection refused"))
      .mockResolvedValueOnce(answer(502))
      .mockResolvedValueOnce(answer(200, "{}"));
    const read = readAgain(send);
    await vi.advanceTimersByTimeAsync(0);
    expect(isReconnecting()).toBe(true);
    await vi.runAllTimersAsync();
    expect((await read).status).toBe(200);
    expect(send).toHaveBeenCalledTimes(3);
    expect(isReconnecting()).toBe(false);
  });

  it("gives a 502 with a body at once, since the server did answer", async () => {
    const send = vi.fn().mockResolvedValue(answer(502, '{"error":{"code":"x","message":"y"}}'));
    expect((await readAgain(send)).status).toBe(502);
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("tries once with no server, and briefly without a note when quick", async () => {
    setServer(null);
    const local = vi.fn().mockRejectedValue(new TypeError("down"));
    await expect(readAgain(local)).rejects.toThrow("down");
    expect(local).toHaveBeenCalledTimes(1);

    setServer("100.100.1.1:7443");
    const quick = vi.fn().mockRejectedValue(new TypeError("down"));
    const read = readAgain(quick, true);
    const failed = expect(read).rejects.toThrow("down");
    await vi.advanceTimersByTimeAsync(0);
    expect(isReconnecting()).toBe(false);
    await vi.runAllTimersAsync();
    await failed;
    expect(quick).toHaveBeenCalledTimes(4);
  });

  it("gives up after about ten seconds", async () => {
    const send = vi.fn().mockRejectedValue(new TypeError("connection refused"));
    const read = readAgain(send);
    const failed = expect(read).rejects.toThrow("connection refused");
    await vi.runAllTimersAsync();
    await failed;
    expect(send).toHaveBeenCalledTimes(7);
    expect(isReconnecting()).toBe(false);
  });
});
