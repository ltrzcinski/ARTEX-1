"use client";

import * as React from "react";

import Link from "next/link";

import { useMutation } from "@tanstack/react-query";
import {
  CheckCircle2Icon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  KeyRoundIcon,
  NetworkIcon,
  RocketIcon,
  ServerIcon,
  ShieldCheckIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ExplorationGraph } from "@/components/exploration-graph";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { Edge, TaskNode } from "@/lib/types";
import { cn } from "@/lib/utils";

// Guided security-research wizard: an interview (what is it, where does it
// live, what's exposed) instead of a free-text goal box. ARTEX turns the
// answers into scope + a tailored goal and picks which checks apply; the
// final step shows the SAME live exploration graph the task detail page
// uses (components/exploration-graph.tsx), so what the agent is doing and
// on which asset is visible as it happens - this is explicitly an
// educational view, not a dashboard to operate from (open the full task
// page for that, linked at the bottom of the last step).
//
// Reuses existing endpoints only: POST /companies (create+scope in one
// call), POST /tasks, GET /exploration/graph. Nothing new on the backend.

type TargetType = "nas" | "web" | "api" | "network" | "other";

const TARGET_TYPES: { id: TargetType; label: string; hint: string }[] = [
  { id: "nas", label: "NAS / home server", hint: "Synology, QNAP, TrueNAS, …" },
  { id: "web", label: "Web application", hint: "a site or admin console" },
  { id: "api", label: "API", hint: "REST/GraphQL backend" },
  { id: "network", label: "Network device", hint: "router, VPN gateway, camera, …" },
  { id: "other", label: "Something else", hint: "describe it in the next step" },
];

type ServiceKey = "web_admin" | "ssh" | "smb" | "ftp" | "webdav" | "vpn" | "other";

const SERVICES: { id: ServiceKey; label: string; hint: string; checks: string[] }[] = [
  {
    id: "web_admin",
    label: "Admin web panel (HTTPS)",
    hint: "a login page you reach in a browser",
    checks: [
      "authentication and session handling on the admin panel",
      "known CVEs for the installed software version",
      "TLS configuration and security headers",
    ],
  },
  {
    id: "ssh",
    label: "SSH",
    hint: "remote shell access",
    checks: ["weak or default SSH credentials", "SSH daemon version and configuration"],
  },
  {
    id: "smb",
    label: "File shares (SMB/AFP)",
    hint: "network drives, Finder/Explorer shares",
    checks: ["anonymous or over-broad access to shares", "SMB protocol version against known exploits"],
  },
  {
    id: "ftp",
    label: "FTP",
    hint: "file transfer service",
    checks: ["cleartext authentication and unauthenticated access over FTP"],
  },
  {
    id: "webdav",
    label: "WebDAV",
    hint: "browser-mounted file access",
    checks: ["access control and authentication on WebDAV"],
  },
  {
    id: "vpn",
    label: "VPN",
    hint: "remote-access gateway",
    checks: ["VPN service configuration and known vulnerabilities"],
  },
  {
    id: "other",
    label: "Something else is exposed",
    hint: "a service not listed above",
    checks: ["general discovery of exposed ports and services"],
  },
];

function targetTypeLabel(id: TargetType): string {
  return TARGET_TYPES.find((x) => x.id === id)?.label.toLowerCase() ?? "target";
}

function buildGoal(
  targetLabel: string,
  type: TargetType,
  address: string,
  port: string,
  serviceIds: ServiceKey[],
): string {
  const checks = serviceIds.flatMap((id) => SERVICES.find((s) => s.id === id)?.checks ?? []);
  const at = port.trim() ? `${address}:${port.trim()}` : address;
  const label = targetLabel.trim() ? `${targetLabel.trim()} (${at})` : at;
  const focus =
    checks.length > 0
      ? checks.join(", ")
      : "network-exposed services, default credentials, and outdated software versions";
  return `Perform a security assessment of the ${targetTypeLabel(type)} at ${label}. Focus on: ${focus}. Document each confirmed finding with evidence, and never make a change the operator did not ask for.`;
}

type Step = 0 | 1 | 2 | 3 | 4;

export default function WizardPage() {
  const [step, setStep] = React.useState<Step>(0);

  // Step 0
  const [authorized, setAuthorized] = React.useState(false);
  const [targetLabel, setTargetLabel] = React.useState("");

  // Step 1
  const [targetType, setTargetType] = React.useState<TargetType>("nas");
  const [address, setAddress] = React.useState("");
  const [port, setPort] = React.useState("");
  const [services, setServices] = React.useState<Set<ServiceKey>>(new Set());

  // Step 2 (optional)
  const [credUsername, setCredUsername] = React.useState("");
  const [credPassword, setCredPassword] = React.useState("");

  // Step 3
  const [goal, setGoal] = React.useState("");
  const [goalTouched, setGoalTouched] = React.useState(false);

  // Step 4 (post-launch)
  const [taskId, setTaskId] = React.useState<string | null>(null);
  const [nodes, setNodes] = React.useState<TaskNode[]>([]);
  const [edges, setEdges] = React.useState<Edge[]>([]);

  React.useEffect(() => {
    if (!goalTouched) setGoal(buildGoal(targetLabel, targetType, address || "<address>", port, Array.from(services)));
  }, [targetLabel, targetType, address, port, services, goalTouched]);

  React.useEffect(() => {
    if (!taskId) return;
    let cancelled = false;
    const load = () => {
      api
        .explorationGraph(taskId)
        .then((g) => {
          if (cancelled) return;
          setNodes(g.nodes ?? []);
          setEdges(g.edges ?? []);
        })
        .catch(() => {
          /* keep last good data */
        });
    };
    load();
    const stop = setVisibleInterval(load, 10000);
    return () => {
      cancelled = true;
      stop();
    };
  }, [taskId]);

  const launch = useMutation({
    mutationFn: async () => {
      const scopeKind = /^\d{1,3}(\.\d{1,3}){3}$/.test(address.trim()) ? "ip" : "domain";
      const company = await api.createCompany(targetLabel.trim() || address.trim(), [
        { kind: scopeKind, value: address.trim() },
      ]);
      const credentials =
        credUsername.trim() && credPassword.trim()
          ? [{ domain: address.trim(), username: credUsername.trim(), password: credPassword.trim() }]
          : [];
      const task = await api.createTask({
        name: targetLabel.trim() || `Security assessment · ${address.trim()}`,
        description: goal,
        goal,
        companyIds: [company.id],
        credentials,
        turbo: true,
      });
      return task;
    },
    onSuccess: (task) => {
      setTaskId(task.id);
      setStep(4);
      toast.success(t("Task launched"));
    },
    onError: (e: Error) => toast.error(t("Could not launch: {error}", { error: e.message })),
  });

  const canNext =
    (step === 0 && authorized && targetLabel.trim().length > 0) ||
    (step === 1 && address.trim().length > 0) ||
    step === 2 ||
    (step === 3 && goal.trim().length >= 80);

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-5 p-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">{t("Guided security assessment")}</h1>
        <p className="text-muted-foreground text-sm">
          {t(
            "Answer a few questions about the target; ARTEX turns them into a scoped task and shows what it does and where, live.",
          )}
        </p>
      </div>

      {step < 4 && (
        <div className="flex items-center gap-1.5">
          {[0, 1, 2, 3].map((s) => (
            <div key={s} className={cn("h-1.5 flex-1 rounded-full", s <= step ? "bg-foreground" : "bg-muted")} />
          ))}
        </div>
      )}

      {step === 0 && (
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2">
              <ShieldCheckIcon className="text-muted-foreground size-4" />
              <CardTitle className="text-base">{t("Who owns this target?")}</CardTitle>
            </div>
            <CardDescription>
              {t("ARTEX only tests what you explicitly scope in here, and nothing outside it.")}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="wizard-label">{t("Give this target a short name")}</Label>
              <Input
                id="wizard-label"
                placeholder={t("e.g. My Synology NAS")}
                value={targetLabel}
                onChange={(e) => setTargetLabel(e.target.value)}
              />
            </div>
            <div className="flex items-start gap-2.5 text-sm">
              <Checkbox
                id="wizard-authorized"
                checked={authorized}
                onCheckedChange={(v) => setAuthorized(v === true)}
                className="mt-0.5"
              />
              <Label htmlFor="wizard-authorized" className="font-normal">
                {t("I own this device/application, or I am otherwise authorized to test it.")}
              </Label>
            </div>
          </CardContent>
        </Card>
      )}

      {step === 1 && (
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2">
              <ServerIcon className="text-muted-foreground size-4" />
              <CardTitle className="text-base">{t("What is it, and where is it?")}</CardTitle>
            </div>
            <CardDescription>{t("This decides which checks apply - no need to know their names.")}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
              {TARGET_TYPES.map((tt) => (
                <button
                  key={tt.id}
                  type="button"
                  onClick={() => setTargetType(tt.id)}
                  className={cn(
                    "flex flex-col gap-0.5 rounded-lg border p-3 text-left text-sm transition-colors",
                    targetType === tt.id ? "border-foreground bg-muted" : "hover:bg-muted/50",
                  )}
                >
                  <span className="font-medium">{t(tt.label)}</span>
                  <span className="text-muted-foreground text-xs">{t(tt.hint)}</span>
                </button>
              ))}
            </div>

            <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="wizard-address">{t("IP address or hostname")}</Label>
                <Input
                  id="wizard-address"
                  placeholder="192.168.1.50 or nas.local"
                  value={address}
                  onChange={(e) => setAddress(e.target.value)}
                  className="font-mono"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="wizard-port">{t("Port (optional)")}</Label>
                <Input
                  id="wizard-port"
                  placeholder="5001"
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  className="font-mono"
                />
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label>{t("What's reachable on it? Check anything you know of.")}</Label>
              <div className="grid gap-1.5 sm:grid-cols-2">
                {SERVICES.map((svc) => (
                  <div
                    key={svc.id}
                    className="hover:bg-muted/50 flex items-start gap-2.5 rounded-md border p-2.5 text-sm"
                  >
                    <Checkbox
                      id={`wizard-service-${svc.id}`}
                      checked={services.has(svc.id)}
                      onCheckedChange={(v) =>
                        setServices((prev) => {
                          const next = new Set(prev);
                          if (v === true) next.add(svc.id);
                          else next.delete(svc.id);
                          return next;
                        })
                      }
                      className="mt-0.5"
                    />
                    <Label htmlFor={`wizard-service-${svc.id}`} className="font-normal">
                      <span className="block font-medium">{t(svc.label)}</span>
                      <span className="text-muted-foreground block text-xs">{t(svc.hint)}</span>
                    </Label>
                  </div>
                ))}
              </div>
              <p className="text-muted-foreground text-xs">
                {t("Not sure? Leave everything unchecked - ARTEX still discovers what it can reach.")}
              </p>
            </div>
          </CardContent>
        </Card>
      )}

      {step === 2 && (
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2">
              <KeyRoundIcon className="text-muted-foreground size-4" />
              <CardTitle className="text-base">{t("Test account (optional)")}</CardTitle>
            </div>
            <CardDescription>
              {t(
                "A login ARTEX may use to test authenticated areas - never your own personal account, only a dedicated test account.",
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="wizard-user">{t("Username")}</Label>
              <Input id="wizard-user" value={credUsername} onChange={(e) => setCredUsername(e.target.value)} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="wizard-pass">{t("Password")}</Label>
              <Input
                id="wizard-pass"
                type="password"
                value={credPassword}
                onChange={(e) => setCredPassword(e.target.value)}
              />
            </div>
          </CardContent>
        </Card>
      )}

      {step === 3 && (
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2">
              <NetworkIcon className="text-muted-foreground size-4" />
              <CardTitle className="text-base">{t("What ARTEX will do")}</CardTitle>
            </div>
            <CardDescription>
              {t("Assembled from your answers. Edit it directly if you want to steer it further.")}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex flex-wrap gap-1.5">
              <Badge variant="outline" className="font-mono">
                {address.trim()}
                {port.trim() ? `:${port.trim()}` : ""}
              </Badge>
              {Array.from(services).map((id) => (
                <Badge key={id} variant="secondary">
                  {t(SERVICES.find((s) => s.id === id)?.label ?? id)}
                </Badge>
              ))}
              {services.size === 0 && <Badge variant="secondary">{t("Open discovery")}</Badge>}
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="wizard-goal">{t("Goal given to the agent")}</Label>
              <Textarea
                id="wizard-goal"
                value={goal}
                onChange={(e) => {
                  setGoalTouched(true);
                  setGoal(e.target.value);
                }}
                rows={5}
                className="font-mono text-xs"
              />
              <p className="text-muted-foreground text-xs">
                {goal.trim().length < 80
                  ? t("Needs at least 80 characters naming the target ({count}/80).", { count: goal.trim().length })
                  : t("Looks good.")}
              </p>
            </div>
          </CardContent>
        </Card>
      )}

      {step === 4 && taskId && (
        <div className="flex flex-col gap-4">
          <Card>
            <CardContent className="flex items-center gap-3 pt-6">
              <CheckCircle2Icon className="size-5 shrink-0 text-emerald-600 dark:text-emerald-400" />
              <div className="min-w-0 flex-1">
                <div className="font-medium">{t("Task running against {target}", { target: address })}</div>
                <div className="text-muted-foreground text-xs">
                  {t(
                    "Live view below: a goal (green) spawns intents (blue, pulsing while running), which yield facts (amber) and findings (rose).",
                  )}
                </div>
              </div>
              <Button asChild variant="outline" size="sm">
                <Link href={`/function/tasks/detail?id=${encodeURIComponent(taskId)}`}>
                  <ExternalLinkIcon className="size-3.5" />
                  {t("Open full task view")}
                </Link>
              </Button>
            </CardContent>
          </Card>
          <Card>
            <CardContent className="p-0">
              <ExplorationGraph
                nodes={nodes}
                edges={edges}
                taskId={taskId}
                className="h-[65vh]"
                emptyHint={t("Starting…")}
              />
            </CardContent>
          </Card>
        </div>
      )}

      {step < 4 && (
        <div className="flex items-center justify-between">
          <Button variant="outline" onClick={() => setStep((s) => (s - 1) as Step)} disabled={step === 0}>
            <ChevronLeftIcon className="size-4" />
            {t("Back")}
          </Button>
          {step < 3 ? (
            <Button onClick={() => setStep((s) => (s + 1) as Step)} disabled={!canNext}>
              {t("Next")}
              <ChevronRightIcon className="size-4" />
            </Button>
          ) : (
            <Button onClick={() => launch.mutate()} disabled={!canNext || launch.isPending}>
              {launch.isPending ? <Spinner data-icon="inline-start" /> : <RocketIcon className="size-4" />}
              {t("Launch")}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
