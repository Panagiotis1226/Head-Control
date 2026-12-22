import { describe, expect, it } from "vitest";
import { mayStopIn032 } from "./keys";

const since = "2026-12-20T10:00:00Z";
const key = (created: string | null, lastUsed: string | null, state = "valid") => ({ state, created, lastUsed });

describe("mayStopIn032", () => {
  it("names a key made before headscale 0.30 was first seen and not used since", () => {
    expect(mayStopIn032(key("2026-11-01T00:00:00Z", null), since)).toBe(true);
    expect(mayStopIn032(key("2026-11-01T00:00:00Z", "2026-12-19T23:00:00Z"), since)).toBe(true);
    // A key that does not record when it was made is an old one.
    expect(mayStopIn032(key(null, null), since)).toBe(true);
  });

  it("leaves out a key used since, or made since", () => {
    expect(mayStopIn032(key("2026-11-01T00:00:00Z", "2026-12-20T10:00:01Z"), since)).toBe(false);
    expect(mayStopIn032(key("2026-12-21T00:00:00Z", null), since)).toBe(false);
    expect(mayStopIn032(key(null, "2026-12-21T00:00:00Z"), since)).toBe(false);
  });

  it("leaves out keys that no longer work anyway, and says nothing without a time", () => {
    for (const state of ["revoked", "expired", "used"]) {
      expect(mayStopIn032(key("2026-11-01T00:00:00Z", null, state), since)).toBe(false);
    }
    expect(mayStopIn032(key("2026-11-01T00:00:00Z", null), null)).toBe(false);
    expect(mayStopIn032(key("2026-11-01T00:00:00Z", null), "not a time")).toBe(false);
  });
});
