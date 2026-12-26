// Settings → Backup: a copy of Head-Control's own data to download and to
// restore, a readable export of the tailnet, and where the full backup (the
// one that brings machines and keys back) is made: on the server.

import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { apiUrl, post } from "../api/client";
import { CapabilityNotice, Code, ConfirmDialog, errorText } from "../components/common";
import { Button, Card, useToast } from "../components/ui";
import { absoluteTime } from "../lib/format";
import { backupContents, type BackupInfo } from "../lib/backup";

export function BackupTab() {
  const toast = useToast();
  const qc = useQueryClient();
  const picker = useRef<HTMLInputElement>(null);
  // The file chosen for a restore, once the server has said what it holds.
  const [chosen, setChosen] = useState<{ file: File; info: BackupInfo } | null>(null);
  const [checking, setChecking] = useState(false);
  const [restoring, setRestoring] = useState(false);

  const choose = async (file: File | undefined) => {
    if (!file) return;
    setChecking(true);
    try {
      const { backup } = await post<{ backup: BackupInfo }>("/api/backup/restore?dryRun=true", file);
      setChosen({ file, info: backup });
    } catch (e) {
      toast.error("This file cannot be restored", errorText(e));
    } finally {
      setChecking(false);
      if (picker.current) picker.current.value = ""; // the same file can be chosen again
    }
  };

  const restore = async () => {
    if (!chosen) return;
    setRestoring(true);
    try {
      await post<{ restored: BackupInfo }>("/api/backup/restore", chosen.file);
      setChosen(null);
      await qc.invalidateQueries(); // every list on screen may show restored data
      toast.success("Backup restored");
    } catch (e) {
      toast.error("Restore failed", errorText(e));
    } finally {
      setRestoring(false);
    }
  };

  return (
    <div className="space-y-4">
      <Card title="Head-Control's own data">
        <p className="text-sm text-slate-600 dark:text-slate-300">
          The audit log, the policy and DNS record history, key labels and rule names. One file; it
          holds no passwords, keys or login sessions.
        </p>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <a href={apiUrl("/api/backup/database")} download>
            <Button variant="primary">Download backup</Button>
          </a>
          <Button loading={checking} onClick={() => picker.current?.click()}>
            Restore from a backup…
          </Button>
          <input
            ref={picker}
            type="file"
            accept=".db,application/vnd.sqlite3,application/octet-stream"
            className="hidden"
            aria-label="Backup file to restore"
            onChange={(e) => choose(e.target.files?.[0])}
          />
        </div>
        <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">
          A restore replaces this history with the file's. Machines, users, keys and the policy in
          force are headscale's and stay as they are. You stay logged in.
        </p>
      </Card>

      <Card title="Readable export">
        <p className="text-sm text-slate-600 dark:text-slate-300">
          A ZIP of plain files: users, machines, the policy with its comments, auth keys, API keys and
          OAuth clients (names and dates, never the secrets), tags, DNS records, the configuration
          headscale runs with, and Head-Control's history. To look something up later or compare two
          points in time. It cannot be restored.
        </p>
        <div className="mt-3">
          <a href={apiUrl("/api/backup/export")} download>
            <Button>Download export (ZIP)</Button>
          </a>
        </div>
      </Card>

      <Card title="Everything, machines and keys included">
        <p className="text-sm text-slate-600 dark:text-slate-300">
          Machines stay registered and keys stay valid only if headscale's own files come back: its
          database and its private keys. Head-Control cannot reach those, so that backup is made on
          the server, with the script that comes with Head-Control. It also takes Head-Control's
          data, the compose file and <Code>.env</Code>, and encrypts the archive with a passphrase.
        </p>
        <pre className="mt-3 overflow-x-auto rounded-md bg-slate-100 p-3 font-mono text-xs text-slate-800 dark:bg-slate-800 dark:text-slate-200">
          {`curl -fsSLO https://raw.githubusercontent.com/Panagiotis1226/Head-Control/main/deploy/backup/head-control-backup.sh
chmod +x head-control-backup.sh
sudo ./head-control-backup.sh backup --out /root/backups
sudo ./head-control-backup.sh restore /root/backups/<archive>`}
        </pre>
        <p className="mt-2 text-xs text-slate-500 dark:text-slate-400">
          It finds headscale and Head-Control by themselves, in Docker or installed as a service, and
          stops them for the few seconds the copy takes. <Code>--help</Code> lists the options.
        </p>
      </Card>

      <CapabilityNotice level="impossible">
        Headscale's API gives out neither the secrets of its keys nor its private key, so no web
        interface can back up or restore machines and keys. The script above copies the files.
      </CapabilityNotice>

      {chosen && (
        <ConfirmDialog
          title="Restore this backup?"
          danger
          confirmLabel="Restore"
          busy={restoring}
          onCancel={() => setChosen(null)}
          onConfirm={restore}
          message={
            <div className="space-y-2">
              <p>
                <strong>{chosen.file.name}</strong>
                {chosen.info.createdAt && <> — made {absoluteTime(chosen.info.createdAt)}</>}
                {chosen.info.appVersion && <> with Head-Control {chosen.info.appVersion}</>}
              </p>
              <p>It holds: {backupContents(chosen.info).join(", ") || "nothing"}.</p>
              <p>
                The history, labels and rule names Head-Control has now are replaced by these. This
                cannot be undone — download a backup of the current state first if you may want it
                back.
              </p>
            </div>
          }
        />
      )}
    </div>
  );
}
