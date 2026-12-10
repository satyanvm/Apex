"use client";

import { useEffect, useState } from "react";
import { TopBar } from "@/components/shell/topbar";
import { PageContainer, PageTitle } from "@/components/shell/page";
import { Button } from "@/components/ui/button";

type Visitor = { id: string; name?: string; email?: string; firstSeen: string; lastSeen: string; page: string; views: number };
type Result = { visitors: Visitor[]; hasMore: boolean };
const date = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

export default function VisitorsPage() {
  const [offset, setOffset] = useState(0);
  const [revision, setRevision] = useState(0);
  const [data, setData] = useState<Result | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    setData(null);
    setError("");
    async function load() {
      const res = await fetch(`/api/visitors?offset=${offset}`, { cache: "no-store", signal: controller.signal });
      if (!res.ok) throw new Error(res.status === 403 ? "Only the site owner can view visitors." : "Could not load visitors.");
      const result: Result = await res.json();
      if (!controller.signal.aborted) setData(result);
    }
    load().catch((e: Error) => { if (!controller.signal.aborted) setError(e.message); });
    return () => controller.abort();
  }, [offset, revision]);

  return <>
    <TopBar crumbs={[{ label: "Site visitors" }]} />
    <PageContainer>
      <PageTitle title="Site visitors" subtitle="Accounts and anonymous browsers, ordered by their latest page view." actions={<Button variant="outline" onClick={() => setRevision(v => v + 1)}>Refresh</Button>} />
      {error ? <p role="alert">{error}</p> : !data ? <p role="status">Loading visitors…</p> : <>
        <div className="overflow-x-auto rounded-lg border border-border">
          <table className="w-full whitespace-nowrap text-left text-sm">
            <thead className="border-b border-border bg-surface-2 text-xs text-muted"><tr>
              {["Visitor", "First seen", "Last seen", "Last section", "Page views"].map(label => <th key={label} className="px-4 py-3 font-medium">{label}</th>)}
            </tr></thead>
            <tbody className="divide-y divide-border">{data.visitors.map(v => <tr key={v.id}>
              <td className="px-4 py-3"><div className="font-medium">{v.name || "Anonymous browser"}</div><div className="text-xs text-muted">{v.email || v.id.slice(-8)}</div></td>
              <td className="px-4 py-3">{date.format(new Date(v.firstSeen))}</td>
              <td className="px-4 py-3">{date.format(new Date(v.lastSeen))}</td>
              <td className="px-4 py-3 capitalize">{v.page}</td><td className="px-4 py-3 tabular-nums">{v.views.toLocaleString()}</td>
            </tr>)}</tbody>
          </table>
          {!data.visitors.length && <p className="p-6 text-muted">No recorded visitors on this page.</p>}
        </div>
        <div className="mt-4 flex items-center justify-between text-sm text-muted"><span>Page {offset / 50 + 1}</span><div className="flex gap-2">
          <Button variant="outline" disabled={!offset} onClick={() => setOffset(n => n - 50)}>Previous</Button>
          <Button variant="outline" disabled={!data.hasMore} onClick={() => setOffset(n => n + 50)}>Next</Button>
        </div></div>
      </>}
    </PageContainer>
  </>;
}
