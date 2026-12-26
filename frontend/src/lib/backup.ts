// What a Head-Control backup file holds, in words.

/** What the server says about a backup file. */
export type BackupInfo = {
  createdAt?: string;
  appVersion?: string;
  /** Rows per table that a restore would bring. */
  rows: Record<string, number>;
};

// Table name → [one, many], in the order they are shown.
const LABELS: Array<[string, string, string]> = [
  ["audit_log", "audit log entry", "audit log entries"],
  ["policy_versions", "policy version", "policy versions"],
  ["extra_records_versions", "DNS record version", "DNS record versions"],
  ["key_labels", "key label", "key labels"],
  ["acl_rule_meta", "rule name", "rule names"],
  ["registration_handoffs", "registration record", "registration records"],
];

/**
 * The contents of a backup as short phrases ("12 audit log entries"), in a
 * fixed order. Tables the file does not have are left out, since a restore
 * leaves them as they are; a table it has with no rows is named, because a
 * restore empties it.
 */
export function backupContents(info: BackupInfo): string[] {
  const out: string[] = [];
  for (const [table, one, many] of LABELS) {
    const n = info.rows[table];
    if (n === undefined) continue;
    out.push(n === 0 ? `no ${many}` : `${n} ${n === 1 ? one : many}`);
  }
  return out;
}
