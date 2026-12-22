import { describe, expect, it } from "vitest";
import { clientTooOld } from "./format";

describe("clientTooOld", () => {
  it("compares the major and minor number with the minimum", () => {
    expect(clientTooOld("1.84.2", "1.86")).toBe(true);
    expect(clientTooOld("1.9.0", "1.86")).toBe(true);
    expect(clientTooOld("0.99.0", "1.86")).toBe(true);
    expect(clientTooOld("1.86.0", "1.86")).toBe(false);
    expect(clientTooOld("1.94.1-t1234abc", "1.86")).toBe(false);
    expect(clientTooOld("v1.85.9", "1.86")).toBe(true);
    expect(clientTooOld("2.0.0", "1.86")).toBe(false);
  });

  it("does not call a client old when a version is unknown", () => {
    expect(clientTooOld("", "1.86")).toBe(false);
    expect(clientTooOld(undefined, "1.86")).toBe(false);
    expect(clientTooOld("unstable", "1.86")).toBe(false);
    expect(clientTooOld("1.80.0", undefined)).toBe(false);
  });
});
