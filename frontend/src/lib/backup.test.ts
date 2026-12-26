import { describe, expect, it } from "vitest";
import { backupContents } from "./backup";

describe("backupContents", () => {
  it("names each kind of record with its count, in a fixed order", () => {
    expect(
      backupContents({
        rows: { key_labels: 1, audit_log: 12, policy_versions: 3, kv: 4 },
      }),
    ).toEqual(["12 audit log entries", "3 policy versions", "1 key label"]);
  });

  it("says when a restore would empty something", () => {
    expect(backupContents({ rows: { audit_log: 0, policy_versions: 1 } })).toEqual([
      "no audit log entries",
      "1 policy version",
    ]);
  });

  it("leaves out what the file does not have", () => {
    expect(backupContents({ rows: {} })).toEqual([]);
  });
});
