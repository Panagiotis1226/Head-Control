// Every tag a machine has or the policy in force defines, as headscale
// reports them (GET /tags): which are in the policy, and which machines
// have each.

import { Link } from "react-router-dom";
import { useTags } from "../api/queries";
import { errorText } from "../components/common";
import { Badge, Button, Modal } from "../components/ui";

export function TagsOverviewModal({ onFilter, onClose }: { onFilter: (tag: string) => void; onClose: () => void }) {
  const { data: tags, isLoading, error } = useTags();
  const orphaned = (tags ?? []).filter((t) => !t.inPolicy);
  return (
    <Modal title="Tags" onClose={onClose} wide>
      <div className="space-y-3 text-sm">
        {isLoading ? (
          <p className="text-slate-500">Loading tags…</p>
        ) : error ? (
          <p className="text-red-600">Could not load the tags: {errorText(error)}</p>
        ) : (tags ?? []).length === 0 ? (
          <p className="text-slate-500">
            No tags yet. A tag exists once the policy names it in <code className="font-mono">tagOwners</code>; then
            machines and keys can get it.
          </p>
        ) : (
          <ul className="divide-y divide-slate-100 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-700">
            {(tags ?? []).map((t) => (
              <li key={t.tag} className="flex flex-wrap items-start gap-x-3 gap-y-1 px-3 py-2">
                <span className="w-44 shrink-0">
                  <Badge tone="purple">{t.tag}</Badge>
                  {!t.inPolicy && (
                    <span className="mt-1 block">
                      <Badge tone="yellow" title="The policy in force does not name this tag in tagOwners">
                        not in the policy
                      </Badge>
                    </span>
                  )}
                </span>
                <span className="min-w-0 flex-1 basis-48 text-xs text-slate-600 dark:text-slate-300">
                  {t.nodeCount === 0 ? (
                    <span className="text-slate-400">no machines</span>
                  ) : (
                    <>
                      {t.nodes.map((n, i) => (
                        <span key={n.id}>
                          {i > 0 && ", "}
                          <Link to={`/machines/${n.id}`} onClick={onClose} className="hover:underline">
                            {n.name}
                          </Link>
                        </span>
                      ))}
                      {t.nodeCount > t.nodes.length && ` and ${t.nodeCount - t.nodes.length} more`}
                    </>
                  )}
                </span>
                {t.nodeCount > 0 && (
                  <Button className="shrink-0 px-2 py-0.5 text-xs" onClick={() => onFilter(t.tag)}>
                    Show {t.nodeCount === 1 ? "machine" : `${t.nodeCount} machines`}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {orphaned.length > 0 && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            {orphaned.map((t) => t.tag).join(", ")} {orphaned.length === 1 ? "is" : "are"} on machines but not in the
            policy. The machines keep the tag, but headscale refuses to give it to another machine or key until it is
            in <code className="font-mono">tagOwners</code> —{" "}
            <Link to="/acls-beta" onClick={onClose} className="underline">
              add it under ACLs Beta → Tag owners
            </Link>
            .
          </p>
        )}
        <p className="text-xs text-slate-500 dark:text-slate-400">
          From headscale, for the policy in force. Same as <code className="font-mono">headscale nodes tags list</code>.
        </p>
      </div>
    </Modal>
  );
}
