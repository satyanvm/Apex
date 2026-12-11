/**
 * WhatsApp Embedded Signup client (apps/api/internal/services/whatsapp_service.go).
 *
 * The page loads Meta's JS SDK with the public app id + Embedded Signup
 * configuration id, runs FB.login in a popup, and hands the resulting `code`
 * (plus the WABA / phone number the user picked) to the API, which exchanges it
 * server-side and stores an ordinary `pieces.whatsapp` credential.
 */
import type { CredentialSummary } from "@/lib/credentials";

export interface WhatsAppConfig {
  configured: boolean;
  appId?: string;
  configId?: string;
  graphVersion?: string;
}

export interface WhatsAppPhone {
  id: string;
  displayPhoneNumber: string;
  verifiedName: string;
  needsRegistration: boolean;
}

export interface WhatsAppConnectResult {
  credential: CredentialSummary;
  businessAccountId: string;
  phoneNumbers: WhatsAppPhone[];
}

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { "content-type": "application/json", ...(init?.headers ?? {}) },
    cache: "no-store",
  });
  const text = await res.text();
  if (!res.ok) {
    let msg = text.slice(0, 300);
    try {
      const body = JSON.parse(text) as { error?: { message?: string } | string; message?: string };
      msg =
        (typeof body.error === "object" ? body.error?.message : body.error) ?? body.message ?? msg;
    } catch {
      /* not JSON — keep the raw text */
    }
    throw new Error(msg || `Request failed (${res.status})`);
  }
  return (text ? JSON.parse(text) : undefined) as T;
}

export const fetchWhatsAppConfig = () => api<WhatsAppConfig>("/api/integrations/whatsapp/config");

export const connectWhatsApp = (input: {
  code: string;
  wabaId?: string;
  phoneNumberId?: string;
}) =>
  api<WhatsAppConnectResult>("/api/integrations/whatsapp/connect", {
    method: "POST",
    body: JSON.stringify(input),
  });

export const registerWhatsAppNumber = (input: {
  credentialId: string;
  phoneNumberId: string;
  pin: string;
}) =>
  api<{ registered: boolean }>("/api/integrations/whatsapp/register", {
    method: "POST",
    body: JSON.stringify(input),
  });

/* ------------------------------ Facebook SDK ------------------------------ */

type FBLoginResponse = { authResponse?: { code?: string } | null; status?: string };
type FBSDK = {
  init(opts: { appId: string; autoLogAppEvents?: boolean; xfbml?: boolean; version: string }): void;
  login(cb: (r: FBLoginResponse) => void, opts: Record<string, unknown>): void;
};
declare global {
  interface Window {
    FB?: FBSDK;
    fbAsyncInit?: () => void;
  }
}

let sdkPromise: Promise<FBSDK> | null = null;

/**
 * Loads and initialises the SDK once. Call it ahead of the click (on mount) so
 * FB.login runs inside the click's user gesture and the popup isn't blocked.
 */
export function loadFacebookSDK(appId: string, version: string): Promise<FBSDK> {
  if (sdkPromise) return sdkPromise;
  sdkPromise = new Promise<FBSDK>((resolve, reject) => {
    if (window.FB) {
      window.FB.init({ appId, autoLogAppEvents: true, xfbml: false, version });
      resolve(window.FB);
      return;
    }
    window.fbAsyncInit = () => {
      window.FB!.init({ appId, autoLogAppEvents: true, xfbml: false, version });
      resolve(window.FB!);
    };
    const s = document.createElement("script");
    s.src = "https://connect.facebook.net/en_US/sdk.js";
    s.async = true;
    s.defer = true;
    s.crossOrigin = "anonymous";
    s.onerror = () => {
      sdkPromise = null;
      reject(new Error("Couldn't load Facebook's login script (blocked by an ad blocker?)"));
    };
    document.body.appendChild(s);
  });
  return sdkPromise;
}

export interface SignupResult {
  code: string;
  wabaId?: string;
  phoneNumberId?: string;
}

/**
 * Opens Meta's Embedded Signup popup. Resolves with the code and, when Meta
 * reports them, the picked WABA and phone number; rejects when the user closes
 * the popup or signup is abandoned.
 */
export function runEmbeddedSignup(fb: FBSDK, configId: string): Promise<SignupResult> {
  return new Promise((resolve, reject) => {
    let session: { wabaId?: string; phoneNumberId?: string; cancelled?: string } = {};
    const onMessage = (event: MessageEvent) => {
      let host = "";
      try {
        host = new URL(event.origin).hostname;
      } catch {
        return;
      }
      if (host !== "facebook.com" && !host.endsWith(".facebook.com")) return;
      try {
        const data = typeof event.data === "string" ? JSON.parse(event.data) : event.data;
        if (data?.type !== "WA_EMBEDDED_SIGNUP") return;
        if (String(data.event).startsWith("FINISH")) {
          session = { wabaId: data.data?.waba_id, phoneNumberId: data.data?.phone_number_id };
        } else if (data.event === "CANCEL") {
          session = { cancelled: data.data?.current_step ?? "cancelled" };
        }
      } catch {
        /* other Facebook messages aren't JSON — ignore */
      }
    };
    window.addEventListener("message", onMessage);

    // FB.login rejects async callbacks, so this one stays synchronous.
    fb.login(
      (response) => {
        // The session-info message can land just after the callback.
        window.setTimeout(() => {
          window.removeEventListener("message", onMessage);
          const code = response.authResponse?.code;
          if (!code) {
            reject(
              new Error(
                session.cancelled
                  ? "WhatsApp signup was closed before it finished."
                  : "Facebook login was cancelled.",
              ),
            );
            return;
          }
          resolve({ code, wabaId: session.wabaId, phoneNumberId: session.phoneNumberId });
        }, 300);
      },
      {
        config_id: configId,
        response_type: "code",
        override_default_response_type: true,
        extras: { setup: {}, featureType: "", sessionInfoVersion: "3" },
      },
    );
  });
}
