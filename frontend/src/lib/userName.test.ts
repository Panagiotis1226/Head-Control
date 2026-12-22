import { describe, expect, it } from "vitest";
import { userNameError } from "./userName";

describe("userNameError", () => {
  it("takes what headscale 0.30 takes", () => {
    for (const ok of ["al", "alice", "alice.b", "alice_b-2", "alice@example.com", "7even", "0x", "42", "żaneta", "用户1", "a@", "a.b@c-d.example"]) {
      expect([ok, userNameError(ok)]).toEqual([ok, null]);
    }
  });

  it("holds back what headscale refuses", () => {
    expect(userNameError("a")).toMatch(/at least 2/);
    expect(userNameError("é")).toMatch(/at least 2/);
    expect(userNameError("-alice")).toMatch(/starts with/);
    expect(userNameError("@alice")).toMatch(/starts with/);
    expect(userNameError("_alice")).toMatch(/starts with/);
    expect(userNameError("alice bob")).toMatch(/not a space/);
    expect(userNameError("alice!")).toMatch(/“!”/);
    expect(userNameError("alice/bob")).toMatch(/“\/”/);
    expect(userNameError("a@b@c")).toMatch(/at most one @/);
  });
});
