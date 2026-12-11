"use client";

import * as React from "react";
import { CheckCircle2, Loader2, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { CredentialSummary } from "@/lib/credentials";
import {
  connectWhatsApp,
  fetchWhatsAppConfig,
  loadFacebookSDK,
  registerWhatsAppNumber,
  runEmbeddedSignup,
  type WhatsAppConfig,
  type WhatsAppConnectResult,
} from "@/lib/whatsapp";

/**
 * "Continue with Facebook" block shown at the top of the WhatsApp credential
 * dialog. Runs Meta's Embedded Signup popup and stores the result as a
 * pieces.whatsapp credential, so nobody types tokens or account ids. When a
 * picked number isn't on the Cloud API yet it asks for a 6-digit PIN to
 * activate it before handing the credential back.
 *
 * Renders nothing while the API reports WhatsApp connect as unconfigured, so
 * the manual form below stays the only option on such deployments.
 */
export function WhatsAppConnect({
  onConnected,
  disabled,
}: {
  onConnected: (cred: CredentialSummary) => void | Promise<void>;
  disabled?: boolean;
}) {
  const [config, setConfig] = React.useState<WhatsAppConfig | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [result, setResult] = React.useState<WhatsAppConnectResult | null>(null);

  React.useEffect(() => {
    let alive = true;
    fetchWhatsAppConfig()
      .then((c) => {
        if (!alive) return;
        setConfig(c);
        // Preload so FB.login runs inside the click and the popup isn't blocked.
        if (c.configured && c.appId && c.graphVersion) {
          loadFacebookSDK(c.appId, c.graphVersion).catch((e: Error) => alive && setError(e.message));
        }
      })
      .catch(() => alive && setConfig({ configured: false }));
    return () => {
      alive = false;
    };
  }, []);

  if (!config?.configured) return null;

  const start = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      const fb = await loadFacebookSDK(config.appId!, config.graphVersion!);
      const signup = await runEmbeddedSignup(fb, config.configId!);
      const res = await connectWhatsApp(signup);
      if (res.phoneNumbers.some((p) => p.needsRegistration)) {
        setResult(res); // ask for a PIN first
        setBusy(false);
        return;
      }
      await onConnected(res.credential);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn't connect WhatsApp");
      setBusy(false);
    }
  };

  if (result) {
    return <ActivateNumbers result={result} onDone={() => onConnected(result.credential)} />;
  }

  return (
    <div className="rounded-md border border-border bg-surface-2 px-3 py-3">
      <p className="text-[12px] text-muted mb-2">
        Log in with Facebook and pick your WhatsApp Business number. The token and account ID are
        filled in for you.
      </p>
      <Button
        type="button"
        variant="primary"
        size="sm"
        className="w-full"
        onClick={start}
        disabled={busy || disabled}
      >
        {busy ? <Loader2 className="size-3.5 animate-spin" /> : null}
        {busy ? "Waiting for Facebook…" : "Continue with Facebook"}
      </Button>
      {error && (
        <p className="mt-2 flex items-start gap-1 text-[11px] text-danger break-words">
          <TriangleAlert className="size-3 shrink-0 mt-0.5" />
          {error}
        </p>
      )}
      <div className="mt-3 flex items-center gap-2 text-[11px] text-faint">
        <span className="h-px flex-1 bg-border" />
        or enter the values manually
        <span className="h-px flex-1 bg-border" />
      </div>
    </div>
  );
}

/** PIN step for numbers that aren't on the Cloud API yet. */
function ActivateNumbers({
  result,
  onDone,
}: {
  result: WhatsAppConnectResult;
  onDone: () => void | Promise<void>;
}) {
  const pending = result.phoneNumbers.filter((p) => p.needsRegistration);
  const [phoneId, setPhoneId] = React.useState(pending[0]?.id ?? "");
  const [pin, setPin] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const activate = async () => {
    setBusy(true);
    setError(null);
    try {
      await registerWhatsAppNumber({ credentialId: result.credential.id, phoneNumberId: phoneId, pin });
      await onDone();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Couldn't activate the number");
      setBusy(false);
    }
  };

  return (
    <div className="rounded-md border border-border bg-surface-2 px-3 py-3 space-y-2.5">
      <p className="flex items-center gap-1.5 text-[12px] text-fg">
        <CheckCircle2 className="size-3.5 text-success shrink-0" />
        Connected as “{result.credential.name}”
      </p>
      <p className="text-[12px] text-muted">
        {pending.length === 1 ? "This number isn't" : "These numbers aren't"} active on the WhatsApp
        Cloud API yet. Choose a 6-digit PIN to activate one. If the number already has two-step
        verification, enter that PIN.
      </p>
      {pending.length > 1 && (
        <select
          value={phoneId}
          onChange={(e) => setPhoneId(e.target.value)}
          className="w-full h-9 rounded-md border border-border bg-surface px-3 text-[13px] text-fg"
        >
          {pending.map((p) => (
            <option key={p.id} value={p.id}>
              {p.displayPhoneNumber || p.id}
            </option>
          ))}
        </select>
      )}
      <Input
        inputMode="numeric"
        autoComplete="off"
        maxLength={6}
        value={pin}
        onChange={(e) => setPin(e.target.value.replace(/\D/g, "").slice(0, 6))}
        placeholder="6-digit PIN"
        className="text-[13px]"
      />
      {error && <p className="text-[11px] text-danger break-words">{error}</p>}
      <div className="flex gap-2">
        <Button type="button" variant="ghost" size="sm" onClick={() => onDone()} disabled={busy}>
          Skip for now
        </Button>
        <Button
          type="button"
          variant="primary"
          size="sm"
          className="flex-1"
          onClick={activate}
          disabled={busy || pin.length !== 6 || !phoneId}
        >
          {busy ? <Loader2 className="size-3.5 animate-spin" /> : null}
          Activate number
        </Button>
      </div>
    </div>
  );
}
