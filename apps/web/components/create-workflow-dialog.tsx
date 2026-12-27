"use client";

import * as React from "react";
import { useRouter } from "next/navigation";
import { Sparkles, Loader2, Mail, Clock, Calendar, ArrowRight } from "lucide-react";
import { Dialog, DialogHeader } from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { AgentGlyph } from "@/components/agent-glyph";
import { planWorkflow, createWorkflow, type WorkflowPlan } from "@/lib/api";
import { PENDING_PROMPT_KEY } from "@/lib/auth";
import type { AgentRole } from "@/lib/types";

type RunDelayOption = "" | "15m" | "1h" | "6h" | "1d";

const RUN_DELAY_OPTIONS: { value: RunDelayOption; label: string }[] = [
  { value: "", label: "None" },
  { value: "15m", label: "In 15m" },
  { value: "1h", label: "In 1h" },
  { value: "6h", label: "In 6h" },
  { value: "1d", label: "In 1d" },
];

const EXAMPLE =
  "Every morning, read new support emails, draft a reply to each from our help docs, and send the drafts to Priya to approve before they go out.";

/**
 * The "prompt → workflow" composer. You describe what you want in plain English; we
 * compile it (server-side, /api/workflows/plan) into an agent graph. Preview is
 * on demand — compilation runs a full LLM map-reduce, so it must never fire while
 * the user is still typing. On create, we redirect to the new workflow so you can
 * run it immediately.
 */
export function CreateWorkflowDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const router = useRouter();
  const [prompt, setPrompt] = React.useState("");
  const [runAfter, setRunAfter] = React.useState<RunDelayOption>("");
  const [plan, setPlan] = React.useState<WorkflowPlan | null>(null);
  const [planning, setPlanning] = React.useState(false);
  const [creating, setCreating] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const onPreview = async () => {
    const text = prompt.trim();
    if (!text || planning) return;
    setPlanning(true);
    try {
      const p = await planWorkflow({ prompt: text });
      setPlan(p);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to plan");
    } finally {
      setPlanning(false);
    }
  };

  // A preview describes the prompt it was compiled from; editing the prompt
  // invalidates it (no recompile until the user asks again).
  React.useEffect(() => {
    setPlan(null);
  }, [prompt]);

  // Reset on close. On open, pick up a prompt carried over from the playground.
  React.useEffect(() => {
    if (!open) {
      setPrompt("");
      setRunAfter("");
      setPlan(null);
      setError(null);
      setCreating(false);
      return;
    }
    try {
      const pending = sessionStorage.getItem(PENDING_PROMPT_KEY);
      if (pending) {
        sessionStorage.removeItem(PENDING_PROMPT_KEY);
        setPrompt(pending);
      }
    } catch {
      // Storage blocked: start empty.
    }
  }, [open]);

  const onCreate = async () => {
    if (!prompt.trim()) return;
    setCreating(true);
    setError(null);
    try {
      const { slug } = await createWorkflow({
        prompt: prompt.trim(),
        ...(runAfter ? { runAfter } : {}),
      });
      onOpenChange(false);
      router.push(`/workflows/${slug}`);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to create workflow");
      setCreating(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange} className="max-w-[620px]">
      <DialogHeader
        title="New workflow"
        subtitle="Describe what should happen, when, and who approves it. We compile it into a graph you can edit."
        onClose={() => onOpenChange(false)}
      />
      <div className="space-y-4 px-5 py-4">
        <div>
          <textarea
            autoFocus
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder={EXAMPLE}
            rows={4}
            className="w-full resize-none rounded-md border border-border bg-surface px-3 py-2.5 text-[13px] leading-relaxed text-fg placeholder:text-faint/70 transition-colors focus:border-accent/50 focus:outline-none focus:ring-2 focus:ring-accent/25"
          />
          <button
            onClick={() => setPrompt(EXAMPLE)}
            className="mt-1.5 inline-flex items-center gap-1.5 text-[11px] text-muted transition-colors hover:text-fg"
          >
            <Sparkles className="size-3" /> Use the example
          </button>
        </div>

        {/* One-shot deferred run (recurring schedules belong in the prompt) */}
        <div className="space-y-1.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1.5 text-[12px] font-medium text-muted">
              <Clock className="size-3.5" /> Run once after
            </span>
            <Segmented<RunDelayOption>
              size="sm"
              value={runAfter}
              onChange={setRunAfter}
              options={RUN_DELAY_OPTIONS}
            />
          </div>
          <p className="text-[11px] text-faint">
            Runs this workflow once after a delay. For recurring cadences (daily, weekdays, weekly), include them in your prompt.
          </p>
        </div>

        {/* On-demand preview of the compiled graph */}
        <div className="rounded-lg border border-border bg-surface-2/40 p-3">
          <div className="mb-2 flex items-center justify-between">
            <span className="text-[11px] font-semibold uppercase tracking-wider text-ghost">
              Preview
            </span>
            {planning ? (
              <Loader2 className="size-3.5 animate-spin text-faint" />
            ) : (
              <button
                onClick={onPreview}
                disabled={!prompt.trim()}
                className="inline-flex items-center gap-1.5 text-[11px] text-muted transition-colors hover:text-fg disabled:cursor-not-allowed disabled:opacity-50"
              >
                <Sparkles className="size-3" /> Preview
              </button>
            )}
          </div>

          {!plan && !planning && (
            <p className="py-3 text-center text-[12px] text-faint">
              Describe your workflow, then hit Preview to see the agents you’ll get.
            </p>
          )}

          {plan && (
            <div className="space-y-3">
              <div className="text-[13px] font-medium text-fg">{plan.name}</div>
              <div className="flex flex-wrap gap-1.5">
                {plan.nodes.map((n) => (
                  <span
                    key={n.key}
                    className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface px-2 py-1 text-[11px] text-muted"
                  >
                    <AgentGlyph role={n.role as AgentRole} size="sm" />
                    {n.name}
                  </span>
                ))}
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-faint">
                {typeof plan.defaultInput.email === "string" && plan.defaultInput.email && (
                  <span className="inline-flex items-center gap-1">
                    <Mail className="size-3" /> {plan.defaultInput.email as string}
                  </span>
                )}
                {plan.schedule && (
                  <span className="inline-flex items-center gap-1">
                    <Calendar className="size-3" /> Recurring: {plan.schedule}
                  </span>
                )}
                <span>{plan.nodes.length} agents</span>
              </div>
            </div>
          )}
        </div>

        {error && (
          <div className="rounded-md border border-danger/30 bg-danger-bg px-3 py-2 text-[12px] text-danger">
            {error}
          </div>
        )}
      </div>

      <div className="flex items-center justify-end gap-2 border-t border-border px-5 py-3">
        <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
          Cancel
        </Button>
        <Button variant="primary" size="sm" onClick={onCreate} disabled={!prompt.trim() || creating}>
          {creating ? <Loader2 className="size-4 animate-spin" /> : <ArrowRight className="size-4" />}
          Create workflow
        </Button>
      </div>
    </Dialog>
  );
}
