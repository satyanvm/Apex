# Workflow Apex

Describe a workflow in plain English and get a typed graph you can edit, then run it
durably. It is built for automation work you deliver to clients: steps that read email
and documents, call APIs and 700+ integrations, wait for a person to approve a draft,
retry when something flakes, and alert you when a run fails.

```text
"Every morning, read new support emails, draft a reply to each from our docs,
 and send the drafts to Priya to approve before they go out."
        |
        v   compile (route -> map -> reduce, validated, repaired)
 trigger.schedule -> pieces.gmail.* -> logic.loop -> agent.llm -> human.approval -> pieces.gmail.*
        |
        v   run on Temporal: one activity per node, resumes at the exact node after a crash
```

It is Apex (the prompt-to-DAG engine) plus the generic product work from the Agently
fork: OAuth sign-in for integrations, builder debugging, per-step failure handling,
human approvals and real schedules. Agently's marketing features (brand voice,
competitor tracking, playbooks and the publish-only-after-approval rule) are left out.

## What's in it

- **Prompt to graph.** A Go planner narrows ~6,700 integration actions with embeddings,
  picks candidates with a small model and writes the graph with a strong one.
  Validators check node types, config and `{{outputs.x.y}}` references, and send errors
  back to the model to repair.
- **Durable runs.** The Python reasoner runs each node as a Temporal activity, with
  independent branches in parallel. Cancelling a run stops its Temporal workflow.
- **Human approval** (`human.approval`). A run pauses until someone approves, edits or
  rejects the draft in the **Inbox**; the next step uses the approved text.
- **Failure handling.** Per-step retries, timeout and continue-on-fail, plus a
  workflow-level error workflow with Slack or email alerts.
- **Builder debugging.** Run a single step, pin data, see each node's input and output,
  and drag fields into templates.
- **Integrations.** OAuth2 sign-in for pieces that support it, with token refresh.
  707 Activepieces packages run on a separate Node worker.
- **Schedules.** Daily, weekdays, weekly and cron schedules.
- **Page monitoring.** `intel.snapshotPage` and `intel.diffPage` store page versions and
  report what changed, for price or content watching.

## Run it

Needs Docker, Go, Node with pnpm, Python 3.12+, and Ollama with `nomic-embed-text`
(or a Gemini key) for catalog embeddings.

```bash
cp .env.example .env        # add GEMINI_API_KEY, BROWSERBASE_*, SMTP_* as needed
pnpm install
(cd apps/reasoner && python3 -m venv .venv && ./.venv/bin/pip install -e .)
(cd apps/pieces-worker && npm ci && npm run build)
pnpm agently                # web http://localhost:3002, API http://localhost:8092
```

A fresh database needs the migrations in `packages/db/migrations`. Docker applies them
the first time the Postgres volume is created; on an existing server, apply them in
order with `psql` (0002 and 0004 are Supabase-only and skipped).

### Running beside the original Apex

This checkout can run at the same time as `../DAGly`. It shares the Postgres, Temporal
and Langfuse containers but uses its own database (`workflow_apex`), its own Temporal
task queues (`workflow-apex-reasoner`, `workflow-apex-pieces`), API port 8092 and web
port 3002. The start script leaves shared containers alone if they are already up, and
only stops its own processes.

## Tests

```bash
(cd apps/api && go test ./...)
(cd apps/reasoner && AGENTLY_TEST_DATABASE_URL=postgresql://agently:agently@localhost:5433/workflow_apex_test \
   ./.venv/bin/python -m pytest -q)
(cd apps/pieces-worker && npm test)
(cd apps/web && npx tsc --noEmit)
```

## Known gaps

- Single workspace: no per-client tenancy or user accounts yet.
- Incoming webhooks are not signed.
- Compiles are not deterministic: the same prompt can produce different graphs.
- Internal names still say "agently" (the Go module, scripts, database user).
  Renaming them is cosmetic and left for later.
