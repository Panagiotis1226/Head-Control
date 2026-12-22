// Access Controls: CodeMirror HuJSON editor with server-side validation
// (headscale's own checks, with each problem marked on its line), saving in
// both policy modes, UI-local version history with diff + rollback, and
// warn-only lints for headscale 0.30 policy semantics.

import { json } from "@codemirror/lang-json";
import { MergeView } from "@codemirror/merge";
import { EditorState, StateEffect, StateField } from "@codemirror/state";
import { Decoration, EditorView, keymap, lineNumbers, type DecorationSet } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { useEffect, useMemo, useRef, useState } from "react";
import { ApiError, policyInvalid } from "../api/client";
import {
  checkPolicy,
  getPolicyVersion,
  usePolicy,
  usePolicyVersions,
  useSavePolicy,
} from "../api/queries";
import type { PolicyInvalidDetails, PolicyVersion } from "../api/types";
import { PageHeader } from "../components/Layout";
import { CliHint, Code, ConfirmDialog, PolicyReloadPending, errorText } from "../components/common";
import { Badge, Button, Card, Input, Modal, cn, useToast } from "../components/ui";
import { relativeTime } from "../lib/format";
import { contentHints } from "./policyHints";

// ---- problem lines ----

// Lines headscale found a problem on are tinted in the editor. The marks are
// set from a check or a refused save and cleared by the next edit.
const setProblemLines = StateEffect.define<number[]>();
const problemLine = Decoration.line({ class: "cm-problem-line" });
const problemLines = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(marks, tr) {
    if (tr.docChanged) marks = Decoration.none;
    for (const e of tr.effects) {
      if (!e.is(setProblemLines)) continue;
      const lines = [...new Set(e.value)].filter((n) => n >= 1 && n <= tr.state.doc.lines).sort((x, y) => x - y);
      marks = Decoration.set(lines.map((n) => problemLine.range(tr.state.doc.line(n).from)));
    }
    return marks;
  },
  provide: (f) => EditorView.decorations.from(f),
});

/** The lines the problems and failed tests of a refused policy point at. */
function problemLineNumbers(d: PolicyInvalidDetails | undefined): number[] {
  if (!d) return [];
  return [...d.policyErrors, ...d.failedTests].map((p) => p.line).filter((n): n is number => typeof n === "number");
}

const SNIPPETS: Array<{ label: string; text: string }> = [
  { label: "grant", text: `{"src": ["group:example"], "dst": ["tag:server"], "ip": ["tcp:443"]}` },
  { label: "acl rule", text: `{"action": "accept", "src": ["group:example"], "dst": ["tag:server:443"]}` },
  { label: "group", text: `"group:example": ["alice@", "bob@"]` },
  { label: "tagOwner", text: `"tag:server": ["group:example"]` },
  { label: "host", text: `"router": "10.0.0.1"` },
  { label: "autoApprover", text: `"autoApprovers": {"routes": {"10.0.0.0/24": ["tag:router"]}, "exitNode": ["tag:exit"]}` },
  { label: "ssh rule", text: `{"action": "accept", "src": ["group:admins"], "dst": ["tag:server"], "users": ["autogroup:nonroot"]}` },
  { label: "ssh own devices", text: `{"action": "accept", "src": ["autogroup:member"], "dst": ["autogroup:self"], "users": ["autogroup:nonroot"]}` },
  { label: "ssh check", text: `{"action": "check", "checkPeriod": "12h", "src": ["group:admins"], "dst": ["tag:server"], "users": ["root"]}` },
  { label: "test", text: `{"src": "alice@", "accept": ["tag:server:443"], "deny": ["tag:db:5432"]}` },
];

// ---- the page ----

export function AclPage() {
  const { data: state, isLoading, refetch } = usePolicy();
  const { data: versions } = usePolicyVersions();
  const save = useSavePolicy();
  const toast = useToast();

  const editorHost = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const [dirty, setDirty] = useState(false);
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<{ ok: boolean; message: string; details?: PolicyInvalidDetails } | null>(
    null,
  );
  const [saveModal, setSaveModal] = useState(false);
  const [comment, setComment] = useState("");
  const [diffVersion, setDiffVersion] = useState<PolicyVersion | null>(null);
  const loadedHash = useRef<string>("");
  // Hash of the server policy the editor content is based on; sent with a
  // save so the server can refuse it when the policy changed in the meantime.
  const baseHash = useRef<string>("");
  const [conflict, setConflict] = useState(false);

  // Mount the editor once.
  useEffect(() => {
    if (!editorHost.current || viewRef.current) return;
    const view = new EditorView({
      parent: editorHost.current,
      state: EditorState.create({
        doc: "",
        extensions: [
          lineNumbers(),
          history(),
          keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
          json(),
          problemLines,
          EditorView.theme({
            "&": { minHeight: "24rem", maxHeight: "60vh" },
            ".cm-scroller": { overflow: "auto", fontFamily: "ui-monospace, monospace" },
            ".cm-problem-line": { backgroundColor: "rgba(239, 68, 68, 0.16)" },
          }),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) {
              setDirty(true);
              setCheckResult(null);
            }
          }),
        ],
      }),
    });
    viewRef.current = view;
    return () => {
      view.destroy();
      viewRef.current = null;
    };
  }, []);

  // Load server policy into the editor when it arrives (only while pristine).
  useEffect(() => {
    const view = viewRef.current;
    if (!view || !state) return;
    if (!dirty && state.policy !== view.state.doc.toString() && loadedHash.current !== state.policy) {
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: state.policy } });
      loadedHash.current = state.policy;
      setDirty(false);
    }
    if (!dirty && state.policy === view.state.doc.toString()) baseHash.current = state.hash;
  }, [state, dirty]);

  const doc = () => viewRef.current?.state.doc.toString() ?? "";
  const hints = useMemo(() => (state ? contentHints(dirty ? doc() : state.policy) : []), [state, dirty, checkResult]);

  // Shows why a check or a save failed. A policy headscale refused comes
  // with its problems; their lines are marked in the editor.
  const showFailure = (e: unknown) => {
    const details = policyInvalid(e);
    setCheckResult({ ok: false, message: errorText(e), details });
    viewRef.current?.dispatch({ effects: setProblemLines.of(problemLineNumbers(details)) });
  };

  const goToLine = (line: number, column?: number | null) => {
    const view = viewRef.current;
    if (!view || line < 1 || line > view.state.doc.lines) return;
    const l = view.state.doc.line(line);
    const pos = Math.min(l.from + Math.max((column ?? 1) - 1, 0), l.to);
    view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: "center" }) });
    view.focus();
  };

  const runCheck = async (): Promise<boolean> => {
    setChecking(true);
    try {
      await checkPolicy(doc());
      viewRef.current?.dispatch({ effects: setProblemLines.of([]) });
      setCheckResult({ ok: true, message: "Policy is valid against the live tailnet (users, nodes, tests all pass)." });
      return true;
    } catch (e) {
      showFailure(e);
      return false;
    } finally {
      setChecking(false);
    }
  };

  // overwrite: save even though the policy changed since it was loaded.
  // Headscale checks the policy as part of the save; one it refuses comes
  // back with its problems, and nothing is stored.
  const doSave = (overwrite = false) => {
    save.mutate(
      { policy: doc(), comment: comment || undefined, baseHash: overwrite ? undefined : baseHash.current || undefined },
      {
        onSuccess: (res) => {
          setSaveModal(false);
          setConflict(false);
          setComment("");
          setDirty(false);
          setCheckResult(null);
          if (res.warning) {
            toast.error("Saved with warning", res.warning);
          } else if (res.reloadPending) {
            toast.error("Policy file written, but headscale does not serve it yet");
          } else if (res.mode === "file") {
            toast.success("Policy file written and reloaded by headscale");
          } else {
            toast.success("Policy applied");
          }
          refetch();
        },
        onError: (e) => {
          if (e instanceof ApiError && e.status === 409 && e.code === "conflict") {
            // Keep the editor content; let the admin decide.
            setSaveModal(false);
            setConflict(true);
            return;
          }
          setConflict(false);
          setSaveModal(false);
          if (policyInvalid(e)) {
            showFailure(e);
            toast.error("Headscale refused the policy — nothing was saved", "The problems are listed below the editor.");
            return;
          }
          toast.error("Save failed", errorText(e));
        },
      },
    );
  };

  const insertSnippet = (text: string) => {
    const view = viewRef.current;
    if (!view) return;
    const pos = view.state.selection.main.head;
    view.dispatch({ changes: { from: pos, insert: text }, selection: { anchor: pos + text.length } });
    view.focus();
  };

  const loadVersion = async (id: number) => {
    const v = await getPolicyVersion(id);
    const view = viewRef.current;
    if (!view || v.content === undefined) return;
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: v.content } });
    setDirty(true);
    setDiffVersion(null);
    toast.success(`Version #${id} loaded into the editor — review and Save to apply`);
  };

  return (
    <>
      <PageHeader
        title="Access Controls"
        subtitle="HuJSON policy: acls/grants, groups, tagOwners, hosts, autoApprovers, ssh, tests"
        actions={
          <>
            <Button onClick={runCheck} loading={checking}>
              Check
            </Button>
            <Button
              variant="primary"
              disabled={!dirty || !state?.writable}
              onClick={() => setSaveModal(true)}
            >
              Save…
            </Button>
          </>
        }
      />

      {state && <ModeBanner state={state} />}

      <div className="grid gap-4 lg:grid-cols-[1fr_16rem]">
        <div className="min-w-0 space-y-3">
          <div
            ref={editorHost}
            className="overflow-hidden rounded-lg border border-slate-200 bg-white dark:border-slate-700 [&_.cm-editor]:bg-white dark:[&_.cm-editor]:bg-slate-900 dark:[&_.cm-content]:text-slate-100 dark:[&_.cm-gutters]:border-slate-700! dark:[&_.cm-gutters]:bg-slate-800! dark:[&_.cm-gutters]:text-slate-500!"
          />
          {isLoading && <p className="text-sm text-slate-500">Loading policy…</p>}

          {checkResult && (
            <div
              className={cn(
                "rounded-md border px-3 py-2 text-sm",
                checkResult.ok
                  ? "border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300"
                  : "border-red-300 bg-red-50 text-red-800 dark:border-red-700 dark:bg-red-950/40 dark:text-red-300",
              )}
            >
              <p className="font-medium">{checkResult.ok ? "✓ Valid" : "✕ Validation failed"}</p>
              {checkResult.details ? (
                <ProblemList details={checkResult.details} onJump={goToLine} />
              ) : (
                <pre className="mt-1 whitespace-pre-wrap font-mono text-xs">{checkResult.message}</pre>
              )}
            </div>
          )}

          {hints.map((h, i) => (
            <div
              key={i}
              className={cn(
                "rounded-md border px-3 py-2 text-xs",
                h.level === "warn"
                  ? "border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200"
                  : "border-sky-300 bg-sky-50 text-sky-900 dark:border-sky-700 dark:bg-sky-950/40 dark:text-sky-200",
              )}
            >
              {h.text}
            </div>
          ))}

          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-xs text-slate-400">Insert:</span>
            {SNIPPETS.map((s) => (
              <button
                key={s.label}
                onClick={() => insertSnippet(s.text)}
                className="rounded-sm border border-slate-200 px-2 py-0.5 text-xs text-slate-600 hover:bg-slate-100 dark:border-slate-700 dark:text-slate-300 dark:hover:bg-slate-800"
              >
                {s.label}
              </button>
            ))}
          </div>
        </div>

        <Card title="History" className="self-start">
          {(versions ?? []).length === 0 ? (
            <p className="text-xs text-slate-400">
              No versions yet — every save (and any change observed outside this UI) is snapshotted
              here.
            </p>
          ) : (
            <ul className="max-h-[50vh] space-y-1.5 overflow-y-auto text-xs">
              {(versions ?? []).map((v) => (
                <li key={v.id} className="rounded-sm border border-slate-200 px-2 py-1.5 dark:border-slate-700">
                  <div className="flex items-center justify-between gap-1">
                    <span className="font-medium">#{v.id}</span>
                    <Badge tone={v.source === "ui" ? "blue" : "gray"}>
                      {v.source === "ui" ? "saved here" : "external"}
                    </Badge>
                  </div>
                  <p className="mt-0.5 text-slate-400">{relativeTime(v.savedAt)}</p>
                  {v.comment && <p className="mt-0.5 italic text-slate-500">{v.comment}</p>}
                  <div className="mt-1 flex gap-2">
                    <button className="text-indigo-600 hover:underline dark:text-indigo-400" onClick={() => setDiffVersion(v)}>
                      diff
                    </button>
                    <button className="text-indigo-600 hover:underline dark:text-indigo-400" onClick={() => loadVersion(v.id)}>
                      load
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          )}
          <p className="mt-3 border-t border-slate-200 pt-2 text-[11px] leading-relaxed text-slate-400 dark:border-slate-700">
            History lives in Head-Control's own database and covers what this UI has observed —
            headscale keeps no policy history itself.
          </p>
        </Card>
      </div>

      {conflict && (
        <ConfirmDialog
          title="The policy changed since you loaded it"
          danger
          confirmLabel="Overwrite with my version"
          busy={save.isPending}
          message={
            <>
              <p>
                It was changed somewhere else in the meantime — another tab or admin, ACLs Beta, or the
                headscale CLI. Nothing has been saved, and your text is still in the editor.
              </p>
              <p className="mt-2">
                Overwriting replaces that change with your version. To look at it first, cancel: it is
                the newest entry under History, where <strong>diff</strong> compares it with your text.
              </p>
            </>
          }
          onCancel={() => setConflict(false)}
          onConfirm={() => doSave(true)}
        />
      )}

      {saveModal && state && (
        <Modal title="Save policy" onClose={() => setSaveModal(false)}>
          <div className="space-y-3 text-sm">
            <p className="text-slate-600 dark:text-slate-300">
              The policy is validated against the live tailnet before applying (including{" "}
              <Code>tests</Code>/<Code>sshTests</Code>).{" "}
              {state.mode === "file"
                ? "The mounted policy file is replaced atomically, then headscale is asked to reload it and answers whether it is in force."
                : "In database mode changes apply and push to nodes immediately."}
            </p>
            <label className="block [&>*+*]:mt-1">
              <span className="text-xs font-medium text-slate-500">Comment (optional, for history)</span>
              <Input value={comment} onChange={(e) => setComment(e.target.value)} placeholder="e.g. allow ci runners to reach the registry" />
            </label>
            <div className="flex justify-end gap-2">
              <Button onClick={() => setSaveModal(false)}>Cancel</Button>
              <Button variant="primary" loading={save.isPending} onClick={() => doSave()}>
                Check &amp; save
              </Button>
            </div>
            <CliHint command="headscale policy set policy.hujson --dry-run && headscale policy set policy.hujson" />
          </div>
        </Modal>
      )}

      {diffVersion && (
        <DiffModal
          version={diffVersion}
          currentDoc={doc() || state?.policy || ""}
          onClose={() => setDiffVersion(null)}
          onLoad={() => loadVersion(diffVersion.id)}
        />
      )}
    </>
  );
}

function ModeBanner({ state }: { state: NonNullable<ReturnType<typeof usePolicy>["data"]> }) {
  if (state.mode === "database") {
    return (
      <div className="mb-4 rounded-md border border-emerald-300 bg-emerald-50 px-3 py-2 text-sm text-emerald-900 dark:border-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-200">
        <Badge tone="green">database mode</Badge>
        <span className="ml-2">Changes apply immediately via the headscale API.</span>
        {state.updatedAt && (
          <span className="ml-2 text-xs opacity-75">Last applied {relativeTime(state.updatedAt)}.</span>
        )}
      </div>
    );
  }
  if (state.mode === "file" && state.fileMounted && state.fileWritable) {
    return (
      <div className="mb-4 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200">
        <Badge tone="yellow">file mode (managed)</Badge>
        <span className="ml-2">
          Headscale reads its policy from <Code>{state.path || "a file"}</Code>. Saving replaces that file and asks
          headscale to reload it.
        </span>
        {state.reloadPending && (
          <div className="mt-2">
            <PolicyReloadPending />
          </div>
        )}
      </div>
    );
  }
  if (state.mode === "file") {
    return (
      <div className="mb-4 space-y-1 rounded-md border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-900 dark:border-red-700 dark:bg-red-950/40 dark:text-red-200">
        <p>
          <Badge tone="red">file mode (read-only)</Badge>
          <span className="ml-2">
            Headscale reads its policy from <Code>{state.path || "a file"}</Code> (<Code>policy.mode: file</Code>) and
            that file isn't mounted writable here.
          </span>
        </p>
        <p className="text-xs">
          To edit from this UI: mount the policy file into the Head-Control container
          (<Code>POLICY_FILE_PATH</Code>), or switch headscale to <Code>policy.mode: database</Code>. The editor
          still works as a scratchpad and <strong>Check</strong> validates against the live server.
        </p>
      </div>
    );
  }
  return null;
}

/**
 * The problems and failed tests of a policy headscale refused. A problem
 * with a place in the text links to its line.
 */
function ProblemList({
  details,
  onJump,
}: {
  details: PolicyInvalidDetails;
  onJump: (line: number, column?: number | null) => void;
}) {
  const where = (line: number | null, column: number | null) =>
    line ? (
      <button
        type="button"
        onClick={() => onJump(line, column)}
        className="mr-1.5 shrink-0 rounded-sm bg-red-100 px-1.5 font-mono text-[11px] font-medium underline-offset-2 hover:underline dark:bg-red-900/60"
        title="Go to this line"
      >
        line {line}
        {column ? `:${column}` : ""}
      </button>
    ) : null;
  const moreErrors = details.policyErrorCount - details.policyErrors.length;
  const moreTests = details.failedTestCount - details.failedTests.length;
  return (
    <ul className="mt-1.5 space-y-1 text-xs">
      {details.policyErrors.map((e, i) => (
        <li key={`e${i}`} className="flex items-start">
          {where(e.line, e.column)}
          <span className="min-w-0 break-words font-mono">{e.message}</span>
        </li>
      ))}
      {moreErrors > 0 && <li>… and {moreErrors} more problems</li>}
      {details.failedTests.map((t, i) => (
        <li key={`t${i}`} className="flex items-start">
          {where(t.line, t.column)}
          <span className="min-w-0 break-words">
            {t.kind === "ssh" ? "SSH test" : "Test"} #{t.index + 1} failed: <span className="font-mono">{t.src}</span> →{" "}
            <span className="font-mono">{t.dst}</span>
            {t.user ? (
              <>
                {" "}
                as <span className="font-mono">{t.user}</span>
              </>
            ) : null}{" "}
            should be <strong>{t.want}</strong>, is <strong>{t.got}</strong>
          </span>
        </li>
      ))}
      {moreTests > 0 && <li>… and {moreTests} more failed tests</li>}
      {details.testsNotRun > 0 && (
        <li>
          {details.testsNotRun} {details.testsNotRun === 1 ? "test was" : "tests were"} not run because the policy has
          problems.
        </li>
      )}
    </ul>
  );
}

function DiffModal({
  version,
  currentDoc,
  onClose,
  onLoad,
}: {
  version: PolicyVersion;
  currentDoc: string;
  onClose: () => void;
  onLoad: () => void;
}) {
  const host = useRef<HTMLDivElement>(null);
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    let mv: MergeView | null = null;
    let cancelled = false;
    getPolicyVersion(version.id).then((v) => {
      if (cancelled || !host.current) return;
      mv = new MergeView({
        parent: host.current,
        a: { doc: v.content ?? "", extensions: [lineNumbers(), json(), EditorView.editable.of(false)] },
        b: { doc: currentDoc, extensions: [lineNumbers(), json(), EditorView.editable.of(false)] },
      });
      setLoaded(true);
    });
    return () => {
      cancelled = true;
      mv?.destroy();
    };
  }, [version.id, currentDoc]);

  return (
    <Modal title={`Version #${version.id} (${relativeTime(version.savedAt)}) vs editor`} onClose={onClose} wide>
      <div className="space-y-3">
        {!loaded && <p className="text-sm text-slate-500">Loading diff…</p>}
        <div
          ref={host}
          className="max-h-[55vh] overflow-auto rounded-sm border border-slate-200 text-xs dark:border-slate-700 [&_.cm-editor]:bg-white dark:[&_.cm-editor]:bg-slate-900 dark:[&_.cm-content]:text-slate-100"
        />
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Close</Button>
          <Button variant="primary" onClick={onLoad}>
            Load #{version.id} into editor
          </Button>
        </div>
      </div>
    </Modal>
  );
}
