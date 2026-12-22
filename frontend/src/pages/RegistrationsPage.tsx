// Registrations: answer what a machine waits for. The code a device shows is
// looked up first, so the page offers the right answer for it: a registration
// is registered to a user (headscale auth register), an SSH check is approved
// (headscale auth approve); either can be rejected. Plus the UI-local history
// of handled auth IDs.

import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { ApiError } from "../api/client";
import {
  lookupAuthRequest,
  useAuthDecision,
  useHandoffs,
  useMeta,
  useRegisterDevice,
  useUsers,
} from "../api/queries";
import type { AuthRequest, Handoff } from "../api/types";
import { PageHeader } from "../components/Layout";
import { CapabilityNotice, CliHint, Code, errorText } from "../components/common";
import {
  Badge,
  Button,
  Card,
  EmptyState,
  Field,
  Input,
  Select,
  Table,
  Td,
  Th,
  useToast,
} from "../components/ui";
import { nodeLabel, relativeTime, userLabel } from "../lib/format";

function isNotFound(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404;
}

const NOT_FOUND_TITLE = "No waiting request with that code";
const NOT_FOUND_HINT =
  "It was answered already or timed out; ask the user to run tailscale up again and send the new code.";

export function RegistrationsPage() {
  const { data: meta } = useMeta();

  return (
    <>
      <PageHeader
        title="Registrations"
        subtitle="Answer interactive device logins and SSH checks"
      />

      <div className="mb-4">
        <CapabilityNotice level="impossible">
          Headscale has no list of waiting requests: the code is a secret the device hands to one person. Ask the
          device's user for the code shown on their registration page. Devices that join with an auth key never
          appear here.
        </CapabilityNotice>
      </div>

      <AnswerCard publicServerUrl={meta?.publicServerUrl ?? ""} />

      <div className="mt-4">
        <HandoffsCard />
      </div>
    </>
  );
}

// ---- look a code up, then answer it ----

function AnswerCard({ publicServerUrl }: { publicServerUrl: string }) {
  const { data: users } = useUsers();
  const [code, setCode] = useState("");
  const [looking, setLooking] = useState(false);
  const [request, setRequest] = useState<AuthRequest | null>(null);
  const [userId, setUserId] = useState("");
  const register = useRegisterDevice();
  const decision = useAuthDecision();
  const toast = useToast();
  const navigate = useNavigate();

  const reset = () => {
    setRequest(null);
    setCode("");
    setUserId("");
  };
  const gone = (e: unknown, title: string) => {
    if (isNotFound(e)) {
      toast.error(NOT_FOUND_TITLE, NOT_FOUND_HINT);
      setRequest(null);
      return;
    }
    toast.error(title, errorText(e));
  };

  const lookup = async () => {
    setLooking(true);
    try {
      setRequest(await lookupAuthRequest(code.trim()));
    } catch (e) {
      gone(e, "Lookup failed");
    } finally {
      setLooking(false);
    }
  };

  const doRegister = () =>
    register.mutate(
      { userId, authId: code.trim() },
      {
        onSuccess: (res) => {
          toast.success(`Registered ${nodeLabel(res.node)}`);
          navigate(`/machines/${res.node.id}`);
        },
        onError: (e) => gone(e, "Registration failed"),
      },
    );

  const decide = (kind: "approve" | "reject") =>
    decision.mutate(
      { authId: code.trim(), kind },
      {
        onSuccess: () => {
          toast.success(kind === "approve" ? "SSH check approved" : "Request rejected");
          reset();
        },
        onError: (e) => gone(e, kind === "approve" ? "Approve failed" : "Reject failed"),
      },
    );

  const busy = register.isPending || decision.isPending;
  const pendingKind = decision.isPending ? decision.variables?.kind : undefined;
  const isRegistration = request?.kind === "registration";
  const isSshCheck = request?.kind === "sshCheck";
  const userName = (users ?? []).find((u) => u.id === userId)?.name;

  return (
    <Card title="Answer a waiting request">
      <div className="space-y-3">
        <Field label="Code or registration URL">
          <div className="flex gap-2">
            <Input
              value={code}
              disabled={!!request}
              onChange={(e) => setCode(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && code.trim() && !request && lookup()}
              placeholder="hskey-authreq-… or the full registration URL"
            />
            {request ? (
              <Button onClick={reset} disabled={busy}>
                Other code
              </Button>
            ) : (
              <Button variant="primary" disabled={!code.trim()} loading={looking} onClick={lookup}>
                Look up
              </Button>
            )}
          </div>
        </Field>

        {!request && (
          <p className="text-xs text-slate-500 dark:text-slate-400">
            On the device, run{" "}
            <Code>{`tailscale up --login-server ${publicServerUrl || "<your-headscale-url>"}`}</Code> — its
            registration page shows the code. SSH rules with the <Code>check</Code> action show one too.
          </p>
        )}

        {isRegistration && (
          <div className="space-y-3 rounded-md border border-slate-200 p-3 dark:border-slate-700">
            <p className="flex flex-wrap items-center gap-2 text-sm text-slate-700 dark:text-slate-200">
              <Badge tone="blue">registration</Badge>
              <span>
                The machine <span className="font-medium">{request.hostname || "(no hostname)"}</span> asks to join.
              </span>
            </p>
            <Field label="Register to user">
              <Select value={userId} onChange={(e) => setUserId(e.target.value)}>
                <option value="">Select a user…</option>
                {(users ?? []).map((u) => (
                  <option key={u.id} value={u.id}>
                    {userLabel(u)}
                  </option>
                ))}
              </Select>
            </Field>
            <div className="flex justify-end gap-2">
              <Button variant="danger" disabled={busy} loading={pendingKind === "reject"} onClick={() => decide("reject")}>
                Reject
              </Button>
              <Button variant="primary" disabled={!userId || busy} loading={register.isPending} onClick={doRegister}>
                Register
              </Button>
            </div>
            <CliHint command={`headscale auth register <auth-id> ${userName || "<user>"}`} />
          </div>
        )}

        {isSshCheck && (
          <div className="space-y-3 rounded-md border border-slate-200 p-3 dark:border-slate-700">
            <p className="flex flex-wrap items-center gap-2 text-sm text-slate-700 dark:text-slate-200">
              <Badge tone="yellow">SSH check</Badge>
              <span>
                <span className="font-medium">{request.source?.name ?? "A machine"}</span> wants to open an SSH
                session to <span className="font-medium">{request.destination?.name ?? "another machine"}</span>.
              </span>
            </p>
            <div className="flex justify-end gap-2">
              <Button variant="danger" disabled={busy} loading={pendingKind === "reject"} onClick={() => decide("reject")}>
                Reject
              </Button>
              <Button variant="primary" disabled={busy} loading={pendingKind === "approve"} onClick={() => decide("approve")}>
                Approve
              </Button>
            </div>
            <CliHint command="headscale auth approve <auth-id>" />
          </div>
        )}

        {request && !isRegistration && !isSshCheck && (
          <div className="space-y-3 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
            <p className="text-slate-700 dark:text-slate-200">
              This is a request of the kind <Code>{request.kind}</Code>, which this Head-Control does not know. It can
              only be rejected here.
            </p>
            <div className="flex justify-end">
              <Button variant="danger" disabled={busy} loading={pendingKind === "reject"} onClick={() => decide("reject")}>
                Reject
              </Button>
            </div>
          </div>
        )}
      </div>
    </Card>
  );
}

// ---- recent handoffs ----

const KIND_TONE: Record<Handoff["kind"], "blue" | "green" | "red"> = {
  register: "blue",
  approve: "green",
  reject: "red",
};

function HandoffsCard() {
  const { data: handoffs, isLoading } = useHandoffs();

  return (
    <Card title="Recent handoffs">
      {isLoading ? (
        <p className="text-sm text-slate-500">Loading history…</p>
      ) : (handoffs ?? []).length === 0 ? (
        <EmptyState title="No registration activity through this UI yet" />
      ) : (
        <Table
          head={
            <>
              <Th>Time</Th>
              <Th>Kind</Th>
              <Th>Auth ID</Th>
              <Th>User</Th>
              <Th>Status</Th>
            </>
          }
        >
          {(handoffs ?? []).map((h) => (
            <tr key={h.id} className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
              <Td>
                <span className="text-xs text-slate-500">{relativeTime(h.time)}</span>
              </Td>
              <Td>
                <Badge tone={KIND_TONE[h.kind]}>{h.kind}</Badge>
              </Td>
              <Td>
                <span title={h.authId} className="block max-w-[12rem] truncate font-mono text-xs">
                  {h.authId}
                </span>
              </Td>
              <Td>{h.userName || "—"}</Td>
              <Td>
                <Badge tone={h.status === "ok" ? "green" : "red"} title={h.detail}>
                  {h.status}
                </Badge>
              </Td>
            </tr>
          ))}
        </Table>
      )}
      <p className="mt-3 text-xs text-slate-500 dark:text-slate-400">
        This history records only auth IDs handled through Head-Control — headscale keeps no
        queryable registration queue.
      </p>
    </Card>
  );
}
