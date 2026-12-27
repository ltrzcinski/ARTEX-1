"use client";

import * as React from "react";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2Icon, KeyRoundIcon, RefreshCwIcon, ShieldIcon, TrashIcon, XCircleIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { t } from "@/i18n";
import { ApiError, api } from "@/lib/api";
import type { BountyCredential, BountyScope, BountyScopeImportResult } from "@/lib/types";
import { useActiveCompanyID } from "@/stores/company/company-store";

// Bug bounty platform integration (HackerOne first). See
// docs/SAAS_EXTENSION_ROADMAP.md and server/sync_bounty.go for the backend
// this page talks to. Scope import and report submission are both
// operator-triggered on this page, not automatic: nothing here runs on a
// schedule or reacts to a finding being created.

function bountyKey(companyId: number | null) {
  return ["bountyCredentials", companyId] as const;
}

export default function BugBountyPage() {
  const companyId = useActiveCompanyID();
  const queryClient = useQueryClient();

  const [programHandle, setProgramHandle] = React.useState("");
  const [apiUsername, setApiUsername] = React.useState("");
  const [apiToken, setApiToken] = React.useState("");
  const [scope, setScope] = React.useState<BountyScope | null>(null);
  const [scopeProgramHandle, setScopeProgramHandle] = React.useState("");

  // mutationFn/queryFn below run only once a Button that requires a company
  // is actually clicked (every trigger site is inside the companyId===null
  // early return below), but the hooks themselves must be declared
  // unconditionally - requireCompany turns the "should never happen" case
  // into an explicit error instead of a non-null assertion.
  const requireCompany = React.useCallback(() => {
    if (companyId === null) throw new Error(t("No company selected"));
    return companyId;
  }, [companyId]);

  const credentialsQuery = useQuery({
    queryKey: bountyKey(companyId),
    queryFn: () => api.bountyCredentials(requireCompany()),
    enabled: companyId !== null,
  });

  const saveCredential = useMutation({
    mutationFn: () =>
      api.saveBountyCredential(requireCompany(), {
        program_handle: programHandle.trim(),
        api_username: apiUsername.trim(),
        api_token: apiToken.trim(),
      }),
    onSuccess: () => {
      toast.success(t("Credentials saved"));
      setApiToken("");
      queryClient.invalidateQueries({ queryKey: bountyKey(companyId) });
    },
    onError: (e: Error) => toast.error(t("Save failed: {error}", { error: e.message })),
  });

  const deleteCredential = useMutation({
    mutationFn: (credId: number) => api.deleteBountyCredential(requireCompany(), credId),
    onSuccess: () => {
      toast.success(t("Credential removed"));
      queryClient.invalidateQueries({ queryKey: bountyKey(companyId) });
    },
    onError: (e: Error) => toast.error(t("Remove failed: {error}", { error: e.message })),
  });

  const pullScope = useMutation({
    mutationFn: (handle: string) => api.bountyScope(requireCompany(), handle),
    onSuccess: (data, handle) => {
      setScope(data);
      setScopeProgramHandle(handle);
    },
    onError: (e: Error) => {
      setScope(null);
      const notFound = e instanceof ApiError && e.status === 404;
      toast.error(
        notFound
          ? t("No saved credentials for program {program}; save credentials first", { program: scopeProgramHandle })
          : t("Scope pull failed: {error}", { error: e.message }),
      );
    },
  });

  const importScope = useMutation({
    mutationFn: () => api.importBountyScope(requireCompany(), scopeProgramHandle),
    onSuccess: (result: BountyScopeImportResult) => {
      toast.success(
        t("Imported {added} asset(s) · {excluded} out-of-scope excluded", {
          added: result.added,
          excluded: result.out_of_scope_excluded,
        }),
      );
    },
    onError: (e: Error) => toast.error(t("Import failed: {error}", { error: e.message })),
  });

  if (companyId === null) {
    return (
      <div className="flex flex-col gap-2 p-6">
        <h1 className="text-2xl font-semibold tracking-tight">{t("Bug bounty")}</h1>
        <p className="text-muted-foreground text-sm">
          {t("Select a company to manage its bug bounty program credentials and scope.")}
        </p>
      </div>
    );
  }

  const credentials: BountyCredential[] = credentialsQuery.data ?? [];
  const connected = credentials.some((c) => c.platform === "hackerone" && c.program_handle === programHandle.trim());

  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-5 p-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">{t("Bug bounty")}</h1>
        <p className="text-muted-foreground max-w-xl text-sm">
          {t(
            "Import a program's scope and submit confirmed findings as HackerOne reports. Nothing the program marks out of scope is ever imported or submitted.",
          )}
        </p>
      </div>

      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <KeyRoundIcon className="text-muted-foreground size-4" />
            <CardTitle className="text-base">{t("Program credentials")}</CardTitle>
            {connected ? (
              <Badge className="bg-emerald-600 hover:bg-emerald-600">
                <CheckCircle2Icon className="size-3" />
                {t("Connected")}
              </Badge>
            ) : (
              <Badge variant="outline">{t("Not connected")}</Badge>
            )}
          </div>
          <CardDescription>
            {t("From HackerOne → Settings → API Token. Stored encrypted; the token is never shown again.")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="grid gap-3 md:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="bounty-program">{t("Program handle")}</Label>
              <Input
                id="bounty-program"
                placeholder="acme-corp"
                value={programHandle}
                onChange={(e) => setProgramHandle(e.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="bounty-user">{t("API username")}</Label>
              <Input
                id="bounty-user"
                placeholder="artex-bot"
                value={apiUsername}
                onChange={(e) => setApiUsername(e.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5 md:col-span-2">
              <Label htmlFor="bounty-token">{t("API token")}</Label>
              <Input
                id="bounty-token"
                type="password"
                placeholder="••••••••••••••••"
                value={apiToken}
                onChange={(e) => setApiToken(e.target.value)}
                className="max-w-md"
              />
            </div>
          </div>
          <div>
            <Button
              onClick={() => saveCredential.mutate()}
              disabled={saveCredential.isPending || !programHandle.trim() || !apiUsername.trim() || !apiToken.trim()}
            >
              {saveCredential.isPending && <Spinner data-icon="inline-start" />}
              {t("Save credentials")}
            </Button>
          </div>

          {credentials.length > 0 && (
            <div className="flex flex-col gap-1.5 border-t pt-3">
              <span className="text-muted-foreground text-xs font-medium uppercase tracking-wide">
                {t("Saved programs")}
              </span>
              {credentials.map((c) => (
                <div key={c.id} className="flex items-center gap-2 text-sm">
                  <Badge variant="outline" className="font-mono text-xs">
                    {c.platform}
                  </Badge>
                  <span className="font-mono">{c.program_handle}</span>
                  <span className="text-muted-foreground">{t("as {user}", { user: c.api_username })}</span>
                  <Button
                    variant="ghost"
                    size="icon"
                    className="text-muted-foreground hover:text-destructive ml-auto size-7"
                    onClick={() => deleteCredential.mutate(c.id)}
                    aria-label={t("Remove credential")}
                  >
                    <TrashIcon className="size-3.5" />
                  </Button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <ShieldIcon className="text-muted-foreground size-4" />
            <CardTitle className="text-base">{t("Scope")}</CardTitle>
          </div>
          <CardDescription>
            {t(
              "Nothing the program marks out of scope — or ineligible — is ever imported, even if it matches a wildcard elsewhere in scope.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="flex flex-wrap items-end gap-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="bounty-pull-program">{t("Program")}</Label>
              <Input
                id="bounty-pull-program"
                placeholder="acme-corp"
                value={programHandle}
                onChange={(e) => setProgramHandle(e.target.value)}
                className="w-48"
              />
            </div>
            <Button
              variant="outline"
              onClick={() => pullScope.mutate(programHandle.trim())}
              disabled={pullScope.isPending || !programHandle.trim()}
            >
              {pullScope.isPending ? <Spinner data-icon="inline-start" /> : <RefreshCwIcon className="size-3.5" />}
              {t("Pull scope")}
            </Button>
          </div>

          {scope && (
            <>
              <div className="grid gap-4 md:grid-cols-2">
                <div className="flex flex-col gap-1.5">
                  <span className="text-xs font-semibold tracking-wide text-emerald-700 uppercase dark:text-emerald-400">
                    {t("In scope · eligible for submission ({count})", { count: scope.in_scope.length })}
                  </span>
                  <div className="flex flex-col gap-1">
                    {scope.in_scope.map((a) => (
                      <div
                        key={a.asset_identifier}
                        className="flex items-center gap-2 rounded-md border border-emerald-500/20 bg-emerald-500/8 px-2.5 py-1.5 text-xs"
                      >
                        <CheckCircle2Icon className="size-3 flex-none text-emerald-600 dark:text-emerald-400" />
                        <span className="flex-1 truncate font-mono">{a.asset_identifier}</span>
                        <Badge variant="outline" className="text-[10px]">
                          {a.asset_type}
                        </Badge>
                      </div>
                    ))}
                    {scope.in_scope.length === 0 && <span className="text-muted-foreground text-xs">{t("None")}</span>}
                  </div>
                </div>
                <div className="flex flex-col gap-1.5">
                  <span className="text-xs font-semibold tracking-wide text-red-700 uppercase dark:text-red-400">
                    {t("Out of scope · excluded ({count})", { count: scope.out_of_scope.length })}
                  </span>
                  <div className="flex flex-col gap-1">
                    {scope.out_of_scope.map((a) => (
                      <div
                        key={a.asset_identifier}
                        className="flex items-center gap-2 rounded-md border border-red-500/20 bg-red-500/6 px-2.5 py-1.5 text-xs"
                      >
                        <XCircleIcon className="size-3 flex-none text-red-600 dark:text-red-400" />
                        <span className="text-muted-foreground flex-1 truncate font-mono line-through decoration-red-500/40">
                          {a.asset_identifier}
                        </span>
                      </div>
                    ))}
                    {scope.out_of_scope.length === 0 && (
                      <span className="text-muted-foreground text-xs">{t("None")}</span>
                    )}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-3 border-t pt-3">
                <span className="text-muted-foreground text-xs">{scope.summary}</span>
                <Button
                  className="ml-auto"
                  disabled={importScope.isPending || scope.in_scope.length === 0}
                  onClick={() => importScope.mutate()}
                >
                  {importScope.isPending && <Spinner data-icon="inline-start" />}
                  {t("Import {count} asset(s) into company scope", { count: scope.in_scope.length })}
                </Button>
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <p className="text-muted-foreground text-xs">
        {t(
          "To submit a finding, open it from the Findings page and use its report-state menu — submission re-verifies the asset is still in scope right before it reaches HackerOne.",
        )}
      </p>
    </div>
  );
}
