"use client";

import * as React from "react";
import { useRouter } from "next/navigation";
import { Play, Loader2 } from "lucide-react";
import { Dialog, DialogHeader } from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { fetchPreflight, launchRun, type RunPreflight } from "@/lib/api";
import { ConnectAccounts } from "@/components/connect-accounts";
import type { Workflow } from "@/lib/types";

type Field = { key: string; label: string; help?: string; list: boolean; initial: string };

const humanize = (key: string) => {
  const words = key.replace(/([a-z])([A-Z])/g, "$1 $2").replace(/[_-]+/g, " ").trim().toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
};

/** The run's editable inputs: the workflow's stored default input (text and lists only). */
function fieldsFor(defaults: Record<string, unknown>): Field[] {
  const out: Field[] = [];
  for (const [key, value] of Object.entries(defaults)) {
    const list = Array.isArray(value);
    if (!list && typeof value !== "string") continue;
    if (list && !(value as unknown[]).every((v) => typeof v === "string")) continue;
    out.push({
      key,
      label: humanize(key),
      list,
      initial: list ? (value as string[]).join(", ") : (value as string),
    });
  }
  return out;
}

/**
 * Launch dialog: pre-fills the workflow's stored default input, lets you tweak them for this one run, then
 * launches and navigates to the live run page. Only changed values are sent;
 * per-run values override the workflow defaults server-side.
 */
export function RunWorkflowDialog({
  open,
  onOpenChange,
  workflow,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  workflow: Workflow;
}) {
  const router = useRouter();
  const defaults = (workflow.defaultInput ?? {}) as Record<string, unknown>;
  const [values, setValues] = React.useState<Record<string, string>>({});
  const [launching, setLaunching] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  // null while loading or when the check itself failed (launch then decides).
  const [preflight, setPreflight] = React.useState<RunPreflight | null>(null);
  const fields = fieldsFor(defaults);

  React.useEffect(() => {
    if (!open) return;
    setValues(Object.fromEntries(fieldsFor(defaults).map((f) => [f.key, f.initial])));
    setError(null);
    setLaunching(false);
    setPreflight(null);
    fetchPreflight(workflow.slug).then(setPreflight).catch(() => setPreflight(null));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const blocked = preflight !== null && !preflight.ready;

  const onLaunch = async (skipCredentialCheck = false) => {
    setLaunching(true);
    setError(null);
    try {
      const input: Record<string, unknown> = {};
      for (const f of fields) {
        const v = (values[f.key] ?? "").trim();
        if (v === f.initial.trim()) continue;
        input[f.key] = f.list ? v.split(/[,\n;]/).map((x) => x.trim()).filter(Boolean) : v;
      }
      const runId = await launchRun(workflow.slug, input, { skipCredentialCheck });
      onOpenChange(false);
      router.push(`/runs/${runId}`);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to launch run");
      setLaunching(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogHeader
        title={`Run ${workflow.name}`}
        subtitle="Tweak the inputs for this run, then launch. You’ll watch it live."
        onClose={() => onOpenChange(false)}
      />
      <div className="space-y-3 px-5 py-4">
        {fields.length === 0 && (
          <p className="text-[12px] text-muted">This workflow takes no inputs.</p>
        )}
        {fields.map((f) => (
          <FieldRow key={f.key} label={f.label} help={f.help}>
            <Input
              value={values[f.key] ?? ""}
              onChange={(e) => setValues((prev) => ({ ...prev, [f.key]: e.target.value }))}
            />
          </FieldRow>
        ))}
        {preflight && !preflight.ready && (
          <ConnectAccounts slug={workflow.slug} preflight={preflight} onChange={setPreflight} />
        )}
        {error && (
          <div className="rounded-md border border-danger/30 bg-danger-bg px-3 py-2 text-[12px] text-danger">
            {error}
          </div>
        )}
      </div>
      <div className="flex items-center justify-end gap-2 border-t border-border px-5 py-3">
        {blocked && (
          <button
            type="button"
            className="mr-auto text-[12px] text-faint underline-offset-2 hover:underline"
            title="Launch anyway, e.g. when the server's environment already provides these tokens"
            onClick={() => onLaunch(true)}
            disabled={launching}
          >
            Run anyway
          </button>
        )}
        <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
          Cancel
        </Button>
        <Button variant="primary" size="sm" onClick={() => onLaunch()} disabled={launching || blocked}>
          {launching ? <Loader2 className="size-4 animate-spin" /> : <Play className="size-4" />}
          Launch run
        </Button>
      </div>
    </Dialog>
  );
}

function FieldRow({ label, help, children }: { label: string; help?: string; children: React.ReactNode }) {
  return (
    <label className="block">
      <span className="mb-1 block text-[12px] font-medium text-muted">{label}</span>
      {children}
      {help && <span className="mt-1 block text-[11px] text-faint">{help}</span>}
    </label>
  );
}
