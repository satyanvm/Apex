"use client";

import { useEffect, useRef } from "react";
import { usePathname } from "next/navigation";

const sections = new Set(["home", "playground", "signin", "signup", "workflows", "dashboard", "agents", "runs", "browser", "notifications", "settings", "visitors"]);

export function VisitTracker() {
  const pathname = usePathname();
  const previous = useRef<string | null>(null);
  useEffect(() => {
    if (!pathname || previous.current === pathname) return;
    previous.current = pathname;
    const section = pathname.split("/")[1] || "home";
    void fetch("/api/public/visit", {
      method: "POST",
      headers: { "X-Apex-Page": sections.has(section) ? section : "other" },
      keepalive: true,
    }).catch(() => {});
  }, [pathname]);
  return null;
}
