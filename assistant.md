# assistant.md: understand Apex, then defend it in an interview

Apex (`satyanvm/Apex`, local checkout `~/projects/DAGly`) is the prompt → DAG
platform: type a request in plain English, get a typed workflow graph, run it
durably on Temporal. It is Agently as it stood at commit `b3b7b440`
(2026-10-16, the head of PR #39), before Agently pivoted to marketing
automation. The code still calls itself "Agently" everywhere (module names,
the `agently-reasoner` queue, the `agently-run-<id>` workflow ids); that is
expected.

This file has two goals:

1. **Understand the code**: what each part does, how the parts connect, and why.
2. **Defend it in an interview**: the pitch, the trade-offs, the bugs found and
   fixed, and the weak spots to own before someone else points them out.

It is local only (listed in `.gitignore`). Paths are relative to the repo
root. Written 2026-10-29 from this repo's code, not from Agently's: every
file, function and number below exists here.

**What Apex does not have** (they arrived in Agently with the pivot, PR #40
onward): OAuth "Sign in with X" for pieces, the builder's Run step / pinned
data / node output inspector, node retry and continue-on-fail settings, the
error workflow and failure alerts, human approvals, the publishing rule,
playbooks, competitor signals. If an interviewer asks about one of those,
the honest answer is "that's in the product fork, not this platform".

---

## 0. How to study this (about 2 weeks part-time)

| Days | Do this | Done when you can… |
|---|---|---|
| 1–2 | Read §1, §2 (the diagram and the six-step list). Run the stack (§11). Compile a prompt, run it, kill the reasoner mid-run, restart it, watch it resume. | draw the §2 diagram from memory |
| 3–6 | The **core 15 files** (§3), in order. Answer each "explain this" out loud. | answer every question in §3 without looking |
| 7–8 | The lifecycles (§2.1–§2.6). Trace one run through the code with log lines. | narrate a run from the Run button to `finish_run`, naming files |
| 9–10 | Design rules (§5), war stories (§12.2). | give each "why X, not Y" answer in under a minute |
| 11–14 | **Change things yourself, without AI help** (§12.5 drills). | make each change, with a test, unaided |

The last row matters most. Being unable to change your own system in a live
interview is what sinks people.

---

## 1. The pitch

### 1.1 Thirty seconds

> "Apex turns a plain-English request into a workflow graph and runs it
> durably. A Go planner compiles the prompt in route → map → reduce stages:
> an embedding prefilter narrows about 6,700 integration actions, a small
> model picks candidates, a strong model writes the DAG, and validators plus
> a repair loop catch the model's mistakes before anything is saved. Graphs
> too big for one model call are written section by section. Execution runs
> on Temporal, one activity per node, independent branches in parallel, so a
> run survives a worker crash and resumes at the exact node."

### 1.2 Two minutes (add the depth)

> "The interesting problems were all about not trusting the model and not
> faking success. The planner never invents a fallback graph: every stage
> either produces something that validates or fails with the reason. Node
> types come from a closed catalog, references like
> `{{outputs.fetch.items}}` are checked against the upstream node's declared
> outputs, and validator errors go back to the model verbatim, twice at most.
> On the runtime side, the workflow code is deterministic, every side effect
> is an activity, and I ship behaviour changes behind `workflow.patched` so
> runs in flight replay on the old path. 707 real Activepieces packages run
> on a separate Node worker, on their own Temporal queue."

### 1.3 Headline numbers

* **Catalog:** 6,758 Activepieces actions and triggers from 707 MIT-licensed packages, plus 208 hand-written nodes in 13 cluster files (15 built-in core types in `builtin.json`).
* **Router recall:** the old lexical prescreen measured **67% recall@12** on the `planeval` golden set (commit `79db810b`). The semantic router + embeddings replaced it. A later run in Agently (2026-10-18) measured 88%; re-run `cmd/planeval` here before quoting a number for Apex.
* **80-node prompt** (`docs/examples/80-node-prompt.md`, run 2026-10-29 on a slightly older snapshot): compiled in **98 s into 75 nodes**, ran in about **322 s for about $0.05** on Gemini.
* **Tests:** 71 Go test functions, 96 reasoner tests (Temporal dev-server tests included), pieces-worker tests.

---

## 2. The whole system on one page

```text
                 ┌──────────────────────────── control plane ───────────────────────────┐
 browser ──► apps/web (Next.js, :3000) ──/api proxy──► apps/api (Go, chi, :8090) ──► Postgres (:5433)
                                                      planner (prompt → DAG)         workflows, versions,
                                                      CRUD, credentials, preflight,  runs, run_agents, logs,
                                                      scheduler, webhooks, poller    credentials, artifacts …
                 └───────────────────────────────────────────────────────────────────────┘
                                                                                   │ runs.status = 'queued'
                 ┌──────────────────────────── execution plane ──────────────────▼───────┐
                 apps/reasoner (Python)                                                   │
                   dispatcher.py  ── polls queued runs → starts workflow agently-run-<id> │
                                     relays cancellations to Temporal                     │
                   worker.py      ── Temporal worker, queue "agently-reasoner"            │
                   workflow.py    ── DynamicWorkflow: deterministic DAG loop              │
                   activities.py  ── one activity per node → engine.py → nodes.py         │
                         │ execute_piece (by name, queue "agently-pieces")                │
                         ▼                                                                │
                 apps/pieces-worker (Node) ── runs real Activepieces packages,            │
                   + HTTP :7391 (dropdown options, trigger runtime)                       │
                 └────────────────────────────────────────────────────────────────────────┘
   Temporal :7233 (UI :8080)     Langfuse :3001 (LLM traces)     Ollama / Gemini / Browserbase
```

**Two planes, Postgres between them.** The control plane decides *what* should
run; the execution plane runs it. The API writes a queued run row; the
reasoner's dispatcher reads it and starts a Temporal workflow. The API has a
Temporal client file (`services/temporal.go`) but does not use it to start
runs: Postgres is the only channel.

**Models are chosen by name** (`services/llm.go`, `reasoner/llm.py`):
`ollama/<m>` is local Ollama, `kimi-*` / `moonshot-*` is Moonshot, anything
else is Gemini. Tiers: `PLANNER_MAP_MODEL` (route + map, cheap),
`PLANNER_MODEL` (outline + author + repair, strong), `PLANNER_EMBED_MODEL`
(prefilter), `REASONER_MODEL` (runtime `agent.llm` nodes).

**The life of a workflow in six steps** (each expanded in §2.1–§2.6):

1. **Author:** prompt → planner (embed prefilter → route → map → reduce → validate → repair) → a typed DAG saved as version 1. Or draw it in the builder (version N+1).
2. **Connect:** nodes that need an account get a stored credential (`__credentialId`) or an env var; a preflight checks them before a run.
3. **Run:** manual, schedule, webhook or polling trigger → a queued run row.
4. **Execute:** dispatcher → Temporal `DynamicWorkflow` → one activity per node (Python handlers, or the Node worker for pieces).
5. **Fail, cancel, resume:** activity retries, fail-fast, cancel, crash recovery.
6. **Observe:** the run page, the Temporal UI, Langfuse.

### 2.1 Author: prompt → typed DAG

Everything here is in `apps/api/internal/services/` unless another path is given.

#### 2.1.0 The pipeline

```text
 create-workflow-dialog.tsx  [Preview] → POST /api/workflows/plan   [Create] → POST /api/workflows
                                     │ WorkflowService.Plan                     │ WorkflowService.Create
                                     └──────────────► CompilePrompt ◄───────────┘          planner.go
   0  RequirePlannerKeys · plan cache · LoadCatalog · basePlan (regex metadata, no LLM)
   1  PREFILTER  embed prompt · dot with 6,758 vectors · best action per piece   piecesembed.go
              → top 100 piece clusters (tie-inclusive) + hand-written clusters, unranked
   2  ROUTE      1 call, map model, 1,024 tok, 75 s → ≤16 clusters, most relevant first  piecesrouter.go
   3  MAP        1 call per routed cluster, 8 at a time, 512 tok, 75 s → ≤12 ids each    planner.go
              → capFairly: round-robin in router order → ≤48 ids
   4  CONTEXT    reduceSystemPrompt: rules + 15 built-in schemas + selected schemas
   5  SIZE       outlineGraph: 1 call, 4,096 tok → estimatedNodes + sections      planner_sections.go
   6  AUTHOR     ≤25 nodes: authorGraphSingle (1 call, 32,000 tok, 180 s)
                 >25 nodes: authorGraphSections (1 call per section, sees prior nodes)
   7  VALIDATE   validateGraph (nodecatalog.go) → validateRefs (graphrefs.go)
   8  REPAIR     errors appended to the SAME conversation · 3 attempts per unit
   9  FINISH     overrides · layoutGraph · servicesOf · cache
 Preview: Plan returned as JSON, nothing saved.
 Create:  unique slug → INSERT workflow → INSERT version 1 "Compiled from prompt" → link it
```

#### 2.1.1 Entry points and the plan cache

* `handler/workflows.go`: `planWorkflow` (dry run) and `createWorkflow` both call `CompilePrompt(ctx, prompt, name, email, schedule)`.
* **Plan cache** (`planner.go planCache`): key `prompt \0 name \0 email \0 schedule`, only successful compiles cached, at most 64 entries, wiped when full, process-local. So Create right after Preview is free. Note it does **not** include which credentials exist (Agently later added that).
* The compile uses `context.Background()`: no overall deadline, only per-call timeouts.

#### 2.1.2 The catalog (`nodecatalog.go`, `piecesindex.go`)

`LoadCatalog()` (built once, `sync.Once`) merges:

1. **Hand-written clusters:** `packages/nodes/catalog/*.json`, 13 files, 208 nodes. `builtin.json` holds the 15 core types: `trigger.manual|webhook|schedule`, `agent.llm|chat`, `tool.browser|http|code|db`, `logic.branch|filter|loop`, `output.email|slack|report`. Each node declares `config[]` (with `required`), `outputs[]` and `credentials[]`.
2. **Activepieces:** `packages/nodes/pieces/index.json` (6,758 actions/triggers from 707 packages), one `pieces.<slug>` cluster per package. Every piece action advertises one output, `result`, because Activepieces declares no output schema.

**Boot preflights** (`cmd/server/main.go`) refuse to start the API when `RequirePlannerKeys`, `RequireNodeCatalog`, `RequirePiecesIndex` or `RequirePieceEmbeddings` fails.

#### 2.1.3 Stage 0: `basePlan` (no model)

Regexes fill a fallback name, topic (`topicFrom`, skipping pronouns), email (`reEmail`), schedule (`scheduleFrom`: "daily HH:MM" or "hourly") and description. The model can override all of it (`overlayMeta`). **The graph always comes from the model**: the old deterministic trigger → research → report fallback was removed because a misconfigured install looked like a working one (see the comment at the top of `planner.go`).

#### 2.1.4 Stage 1: the embedding prefilter (`piecesembed.go`)

* **Offline:** `apps/pieces-worker/src/gen-embeddings.ts` (`npm run gen:embeddings`) embeds `"<piece name> — <label>. <description>. <search terms>"` per action into `embeddings.json` (manifest, per-row hashes) + `embeddings.bin` (float32). Incremental by hash, resumable via `embeddings.partial.*`. The sidecar is generated, not committed.
* **Query:** `prefilterPieceClusters` loads the sidecar once, `checkSidecarMatches` (model and dims must equal `PLANNER_EMBED_MODEL` / `PLANNER_EMBED_DIMS`), `embedQuery` (8 s timeout, unit-normalised so dot = cosine), then `rankPieceClusters`:
  * dot product against every vector (~6,758 × 768 ≈ 5M multiply-adds, milliseconds)
  * a cluster scores its **best single action** (max, not sum, so big pieces aren't favoured)
  * top 100, **tie-inclusive**; hand-written clusters (no vectors) appended unranked
* **Why brute force:** at 7k vectors an in-memory scan costs milliseconds and needs no extra service. A vector DB pays off around 100k+.
* **Failure policy:** a missing sidecar, key or stale model fails the compile. No lexical fallback: it couldn't see synonyms and produced confidently wrong graphs.

#### 2.1.5 Stage 2: the router (`piecesrouter.go routeClusters`)

* `clusterDirectory` renders one line per cluster: `slug — Name [categories]: Action; Action | triggers: …`. Every label listed; "Custom API Call" (in ~455 pieces) stated once in a header.
* One call on the map model: return `{"clusters": [...]}`, most relevant first, at most `PLANNER_MAX_CLUSTERS` (16).
* Only slugs **from the offered directory** count; a bare slug maps to `pieces.<slug>`; `pieces` is accepted as a legacy field. A non-empty answer with nothing valid is an error naming what was picked.
* The order is kept: it's the relevance ranking `capFairly` uses.

#### 2.1.6 Stage 3: map (`planner.go mapPhase`) and `capFairly` (`piecesrouter.go`)

* One goroutine per routed cluster, 8 at a time (semaphore). Input: the request plus `clusterIndex` (`id — label — description` lines). Output `{"nodes": [...]}`, at most 12, kept only if the id exists **and** belongs to that cluster.
* An empty selection is a valid answer. A **failed call fails the compile**, with all failures listed in sorted order. (It used to drop the cluster silently, and the dropped one was usually the integration the user asked for.)
* `capFairly(byCluster, routed, 48)`: clusters take turns contributing their next-best id, in router order, so a cap landing mid-round favours the most relevant cluster. Its predecessor sorted alphabetically and truncated, dropping everything late in the alphabet. The final sort is cosmetic.

#### 2.1.7 Stage 4: the reduce prompt (`reduceSystemPrompt`)

The model's only world knowledge: output contract (`{name, description, schedule, defaultInput, nodes[{key,type,name,dependsOn,config}]}`), GRAPH RULES (types from the list, unique keys, real deps, no cycles, required config, exactly one trigger, end with outputs), DATA FLOW (`{{input.x}}`, `{{outputs.<key>.<field>}}` from listed outputs only, `pieces.*` expose only `result`, branch condition grammar, loop `items` + `{{item}}`), DESIGN GUIDANCE (`agent.llm` is the workhorse, `tool.http` can call any documented API, prefer hand-written over `pieces.*`, keep graphs small), then `nodeSchema()` for the 15 built-ins and every selected id.

#### 2.1.8 Stages 5–6: size, then write (`authorGraph`, `planner_sections.go`)

One reduce call must fit the whole graph JSON in its output budget, which caps a one-shot graph near 30 nodes. So:

1. **`outlineGraph`** (4,096 tokens): `{estimatedNodes, sections[{key, goal, nodes}], defaultInput, …}`. Up to 2 attempts.
2. **Sectioned** when ≥2 sections **and** estimate > `PLANNER_SECTION_THRESHOLD` (25).
3. **Small:** `authorGraphSingle` (32,000 tokens, 180 s). If it hits the output cap (`errOutputCapped`) or times out (`errTimedOut`), the outline was wrong: re-plan with `forceSplit` and write in sections.
4. **Large:** `authorGraphSections` → `authorSection` per section. `sectionRequest` shows the full request, the outline with "WRITE THIS SECTION NOW", the valid `{{input.*}}` keys, and every prior node with its outputs. Each section is validated against the accumulated graph and repaired alone; `sectionProblems` checks the first section has exactly one trigger and later ones none; one timeout per section is forgiven.
5. **`reduceLLM = withQuotaFallback(planLLMWith)`:** a daily-quota error retries once on `PLANNER_FALLBACK_MODEL` when set.

#### 2.1.9 Stages 7–8: validate, then repair

`graphProblems` runs structure first, references only if structure holds (reference errors on a broken graph bury the real problem):

1. **`validateGraph`** (mirrors `reasoner/plan.py topo_order`): non-empty; every key present, unique, matching `^[A-Za-z0-9_-]+$` (references are dotted paths, so no dots); type in the catalog; required config non-empty; deps exist; no cycles (`findCycle`, Kahn's algorithm, reports the stuck keys).
2. **`validateRefs`**: every `{{…}}` in config, nested maps/lists included, plus `logic.loop`'s bare `items` ref, via `checkRef`: `input.<f>` must be in `defaultInput` (skipped for webhook graphs); `outputs.<k>.<f>`: `k` must be a **direct** dependency, and `f` one of `k`'s declared outputs; `item` / `loop` allowed; anything else is "unknown root".

**Repair:** the failed reply is appended as an `assistant` message, then a `user` message listing each error ("node 'x' references {{outputs.hn.items}}: 'hackernews.search' has no output 'items' (its outputs: hits, …)"). 3 attempts per unit (1 + 2 repairs); then the error names the model, the unit and the last complaint. Repair is a retry with new information, not a fallback.

#### 2.1.10 Stage 9 and saving

* **`CompilePrompt`:** caller's name/schedule/email win over the model's; empty name → "Untitled Workflow"; `layoutGraph` (column = longest-path depth, the Go mirror of `plan.py _grid`); `servicesOf` for the preview chips; cache.
* **`WorkflowService.Create`:** compile error → `domain.Upstream("Could not compile…")`; trigger becomes `schedule` when the plan has one; `uniqueSlug` (`ai-digest` → `ai-digest-2` …); three writes to break the FK cycle: INSERT workflow with no version → INSERT version 1 "Compiled from prompt" → UPDATE `current_version_id`.
* **Versions are append-only.** Each run records the version it executed.

#### 2.1.11 The builder path

* `apps/web/components/builder/workflow-builder.tsx` (React Flow). Palette: built-ins from `node-catalog.ts`; integrations and credential types from `integration-catalog.generated.json` / `credential-types.generated.json`, written by `node packages/nodes/build-web.mjs`.
* `apps/web/lib/builder-graph.ts` translates: React Flow `id` ↔ `key`, incoming edges ↔ `dependsOn`, position in `config._position`.
* Save: `PUT /api/workflows/{slug}/graph` → `validate.ParseSaveGraphInput` (1–200 nodes, unique keys, defaults filled, dangling deps silently dropped) → `WorkflowService.SaveGraph` (version N+1 "Saved from builder", link it). **SaveGraph runs no `validateGraph`/`validateRefs` and doesn't touch the schedule**: a broken hand-drawn graph saves and fails at run time.

#### 2.1.12 Model client (`llm.go`)

| Concern | How |
|---|---|
| Provider | `llmProvider(model)` by name; the model argument is honoured on every call |
| JSON only | Ollama `format: json`, Gemini `responseMimeType`, Moonshot `json_object`, plus `extractJSON` (first `{` to last `}`) |
| Truncation | `MAX_TOKENS` / `length` → `errOutputCapped`, which also triggers re-planning in sections |
| Ollama context | `num_ctx` always set (`OLLAMA_NUM_CTX`, 16,384): the default silently truncates |
| Gemini thinking | budget 0 for small calls; reduce gets thinking **on top of** the answer budget |
| Gemini errors | network/5xx retried 3× (2/4/6 s); 429/503 wait the suggested `retryDelay`; daily quota → `errQuotaExhausted` at once |

#### 2.1.13 Gaps to own

1. **No connectivity rule:** in section mode later sections can start new roots not attached to the trigger (seen in the 80-node run). Harmless at run time, ugly in the drawing.
2. **Builder save skips validation** (above). **Dangling deps dropped silently.**
3. **`Create` isn't one transaction:** a crash between the three writes leaves a workflow with no version.
4. **Plan cache is process-local** and doesn't know about credentials.
5. **Hand-written clusters are never ranked** by the prefilter.
6. **Same prompt, different graphs:** validators guarantee *executable*, not *identical*; `planeval` measures the distribution.

### 2.2 Connect: credentials and the preflight

* **Store:** `services/credential_service.go` (CRUD at `/api/credentials`), validated against credential types (`validateCredentialType`). Values are sealed with **AES-256-GCM** (`platform/secretbox.go sealCredentialData`) when `AGENTLY_CREDENTIALS_KEY` is set; `EncryptPlaintextCredentials` upgrades old plaintext rows at boot. The reasoner opens them with the same key (`db.open_credential_data`).
* **Attaching:** the builder's `credential-section.tsx` writes the reserved config key `__credentialId` on the node (`docs/credentials-contract.md`). `POST /workflows/{slug}/credentials` (`ApplyCredential`) attaches one credential to every node of its type.
* **Resolution at run time:** catalog nodes (`nodes._integration`) take each declared key from the selected row, else the process env. `pieces.*` nodes (`activities.prepare_piece_node`) need a selected row with its type's required fields, else `AP_<SLUG>_AUTH`.
* **Preflight** (`services/preflight.go`): walks the current graph with the same rules, executing nothing. `GET /workflows/{slug}/preflight` powers `connect-accounts.tsx`. `RunService.Launch` refuses a manual run that isn't ready (with per-node details); a scheduled or webhook run is recorded as **failed with the reason** instead of running until the first node without a token. `RUN_CREDENTIAL_CHECK=off` disables it.
* **Google "Connect Gmail"** (`integration_service.go`): an OAuth2 flow that stores a Gmail refresh token in `integrations`. **Gap:** its comments point at the retired Go worker, and nothing in the reasoner reads that token today.

**Gaps:** no OAuth for pieces (users paste API keys); env fallback means one deployment-wide key per service.

### 2.3 Run: four ways to a queued row

All four call the same `RunService.Launch` (`services/run_service.go`):

1. look up the workflow; credential preflight (above)
2. `mergeInput(defaultInput, perRunInput)`: per-run values win
3. INSERT run, status `queued`, step "Queued (temporal)", linked to the current version
4. log lines + an activity-feed event; nothing else. Run agents are created later by the reasoner.

| Trigger | Where | Notes |
|---|---|---|
| Manual | `POST /workflows/{slug}/runs` | the Run dialog |
| Schedule | `services/scheduler.go`, every 30 s | only `"daily HH:MM"` and `"hourly"`; **idempotent** by checking for a schedule run already queued at/after the fire time (survives restarts); single-instance assumption |
| Webhook | `POST /api/hooks/{slug}/{nodeKey}` (`handler/hooks.go`) | piece triggers go through the pieces worker's trigger runtime; only the **first** event launches a run; if the worker is down the raw payload is passed through, flagged |
| Polling | `services/piecespoller.go` | polling-strategy piece triggers; at most 3 events (`maxRunsPerPollTick`) launched per tick, the rest dropped with a warning |

**Gaps:** no webhook signature check; polling drops a burst's overflow; the scheduler isn't safe with two API instances.

### 2.4 Execute: dispatcher → `DynamicWorkflow` → one activity per node

#### 2.4.1 Processes and queues

`pnpm agently` starts the API, web, reasoner worker (+ dispatcher) and pieces worker. Two Temporal task queues: `agently-reasoner` (Python workflows and activities) and `agently-pieces` (the Node worker's `execute_piece`).

#### 2.4.2 Dispatch (`reasoner/dispatcher.py`)

Every `REASONER_DISPATCH_INTERVAL_S` (1.5 s): `db.claim_queued_runs()` → for each, `start_workflow` with id `agently-run-<runId>`. A duplicate start is rejected by Temporal (ALREADY_EXISTS), so dispatch is idempotent across restarts and multiple reasoners. Runs with a stored graph go to `DynamicWorkflow`; others to the static `ReasoningWorkflow` (a LangGraph plan → browse → synthesize → deliver graph). Inputs include `pieces_task_queue` and `max_parallel`, because workflow code must never read env (replay would see a different value).

Then `relay_cancellations` (§2.5).

#### 2.4.3 `DynamicWorkflow` (`reasoner/workflow.py`)

* `run` wraps `_run` to catch cancellation (§2.5).
* **`load_graph` activity** fetches the graph, validates it with `plan.build_plan` (topological order), seeds one `run_agents` row per node with a **stable id** (`_stable_agent_id(run_id, key)`, so a replay or resume reuses rows), and returns prior statuses.
* `workflow.patched("parallel-nodes-v1")`: new runs take `_run_parallel`; runs already in flight when it shipped replay `_run_sequential`. A recorded old history is a test fixture (`tests/fixtures/dynamic_workflow_sequential_history.json`).

#### 2.4.4 Parallel mode (`_run_parallel`)

One coroutine per node (`visit`). Each waits on its dependencies' `asyncio.Event`s, then:
* stops if a failure was recorded (fail-fast: nothing new starts)
* **skip:** `plan.should_skip` (an upstream branch closed) → `skip_node`, mark descendants skipped
* **resume:** prior status `succeeded` → reuse, don't re-run
* otherwise take a slot from `asyncio.Semaphore(max_parallel)` (default 8) and run the node
* `logic.loop` → `_fan_out` runs the loop body once per item; a closed gate (`gate_open=False`) skips descendants
* `add_edge` per dependent (the live graph's hand-off arrows), `_progress`
* `finally: finished[key].set()` so a failure or skip never strands dependents

This is deterministic because Temporal replays activity completions in history order. After everything: `finish_run` succeeded, or failed with the first failure's reason.

#### 2.4.5 One node

* **Python node:** `_run_one_safe` → `_run_one` → activity `run_node` (timeout 600 s, 3 attempts) → `engine.execute_one_node` → the handler from `nodes.py` (`@handles("type")`). A node failure is returned as **data** (`failed=True`), not an exception, so the workflow ends cleanly. An activity that exhausts its retries is also turned into a failed node.
* **Handlers** (`nodes.py`): `_agent` (LLM via LangChain, Langfuse callback, usage + cost), `_browser` (Browserbase), `_http` (GET soft-fail, retries 429 with `Retry-After` or jittered backoff, per-host concurrency `HTTP_PER_HOST`), `_code` (subprocess sandbox), `_db_query` (`TOOL_DB_URL`, never the platform DB), `_condition`/`_loop`, `_email` (SMTP), `_slack` (webhook), `_report` (every upstream text section, in order), `_integration` (generic executor for catalog nodes: renders the declared request template with credentials).
* **Templates:** `render` / `render_tpl` resolve `{{input.x}}`, `{{outputs.k.f}}`, `{{item}}`; HTML entities in model output are unescaped (the last pre-pivot fix).
* **Piece node** (`_run_piece_node`), three activities in two languages: `prepare_piece_node` (Python: render props, resolve auth, mark running) → `execute_piece` on `agently-pieces` (Node: load the real Activepieces package and call its action; `schedule_to_start` 30 s, so "no pieces worker" fails fast) → `record_piece_result` (Python: store output, same shape as `run_node`). A config error is non-retryable and its reason reaches the run.

#### 2.4.6 Why a crash doesn't lose work

Every node is one activity with its result in Temporal's history. Kill the worker mid-run: on restart Temporal replays the workflow code, serves completed activities from history without re-running them, and re-schedules only the in-flight one. That's the demo: kill the reasoner mid-run, restart it, watch the run continue from the same node.

### 2.5 Fail, cancel, resume

* **Retries:** activity-level only (`RetryPolicy(maximum_attempts=3)`), plus the HTTP handler's own 429 retries. No per-node retry or continue-on-fail settings.
* **Fail-fast:** the first failure stops new work; running nodes finish; the run is `failed` with that node's reason.
* **Cancel** (fixed in Apex PR #2, `claude/fix-run-cancel`): the API's `RunService.Cancel` only marks the row canceled. The dispatcher's `relay_cancellations` sends Temporal's cancel to `agently-run-<id>` once (stamping `runs.cancel_signaled_at`, migration 0014; "not found" is stamped too). The workflow receives `CancelledError` at whatever it was awaiting, runs `stop_canceled_run` (unfinished nodes → `blocked`, "Canceled"), and re-raises so Temporal records **Cancelled**. All activities use `ActivityCancellationType.ABANDON`: they don't heartbeat, so a cancel request couldn't interrupt them anyway and only raced their completion. `finish_run`, `set_run_progress` and `set_run_running` never overwrite a canceled run.
* **Resume:** reruns reuse stable agent ids; `prior_status == succeeded` nodes are skipped.

**Gaps:** no error workflow or alerts; no per-node timeout setting; the static `ReasoningWorkflow` has no cancel cleanup.

### 2.6 Observe

* **Postgres** (written by the reasoner): `runs` (status, step, progress, usage, cost, `langfuse_trace_id`), `run_agents` (per-node status + summary), `agent_messages` (edges), `run_logs`, `artifacts`, browser sessions/actions/shots.
* **Web** (`app/(app)/runs/[id]/page.tsx`, `components/run-detail.tsx`, `agent-graph.tsx`, `log-viewer.tsx`): **polls** every 2–5 s. The API has an SSE endpoint (`/runs/{id}/logs/stream`, `/events/stream`) the pages don't use.
* **Temporal UI** (:8080): workflow `agently-run-<id>`, one event pair per node activity; the best way to see replay and retries.
* **Langfuse** (:3001, `reasoner/obs.py`): every LLM call is traced with `langfuse_session_id = run_id`, tagged by node; the session id is stored on the run.

---

## 3. The core 15 files

| # | File | Explain this |
|---|---|---|
| 1 | `apps/api/internal/services/planner.go` | Why no fallback graph? What's in the cache key? Why fail on one bad map call? |
| 2 | `services/piecesembed.go` | Why max not sum? Why tie-inclusive? Why brute force? |
| 3 | `services/piecesrouter.go` | Why one router call over the whole directory? What does `capFairly` fix? |
| 4 | `services/planner_sections.go` | How is a 75-node graph written? What triggers re-planning? |
| 5 | `services/nodecatalog.go` | Every rule in `validateGraph`; why no dots in keys |
| 6 | `services/graphrefs.go` | Why only direct dependencies? Why skip input checks for webhooks? |
| 7 | `services/llm.go` | How is truncation detected per provider? Why set `num_ctx`? |
| 8 | `services/workflow_service.go` | The FK cycle; append-only versions; what `SaveGraph` doesn't check |
| 9 | `services/run_service.go` + `preflight.go` | What Launch writes; why scheduled runs fail instead of being refused |
| 10 | `apps/reasoner/reasoner/dispatcher.py` | Why is dispatch idempotent? Why are inputs passed, not read from env? |
| 11 | `reasoner/workflow.py` | Determinism rules; `workflow.patched`; parallel scheduling; cancel |
| 12 | `reasoner/activities.py` | Why failures are data; the piece bracket |
| 13 | `reasoner/nodes.py` | Handler registry; template rendering; HTTP retry and per-host pacing |
| 14 | `reasoner/plan.py` | `topo_order`, `descendants`, `loop_body`, `should_skip` (pure, unit-tested) |
| 15 | `apps/pieces-worker/src/` (execute + trigger runtime) | How a real Activepieces package is loaded and called; why a separate queue |

---

## 4. File map

```text
apps/
  api/                       Go control plane
    cmd/server/main.go       boot preflights, scheduler, poller, HTTP server
    cmd/planeval/            router recall eval
    internal/handler/        HTTP handlers (router.go lists every route)
    internal/services/       planner, catalog, validators, runs, credentials, triggers
    internal/platform/       Postgres repos, secretbox (AES-GCM), logger, bus
    internal/domain/         types, enums, errors
  reasoner/                  Python execution plane
    reasoner/                dispatcher, worker, workflow, activities, engine, nodes, plan, db, obs, llm, browser, sandbox
    tests/                   unit + Temporal dev-server + Postgres tests
  pieces-worker/             Node: execute_piece activity, trigger runtime :7391, gen-embeddings
  web/                       Next.js app (builder, runs, workflows, credentials)
packages/
  nodes/catalog/             13 hand-written cluster files
  nodes/pieces/              index.json (+ generated embeddings sidecar)
  nodes/build-web.mjs        generates the web catalogs
  db/migrations/             0001–0014
docs/                        architecture.md, credentials-contract.md, pieces-runtime-contract.md, examples/
```

---

## 5. Design rules and trade-offs

| Decision | Why | Cost |
|---|---|---|
| Postgres between planes, not RPC | each plane restarts independently; the API stays a plain CRUD service | polling latency (seconds) |
| Temporal, one activity per node | durable per-node checkpoints, replay, retries, visibility for free | determinism discipline; history size on huge graphs |
| Failures as data, not exceptions | the workflow always ends with a status and a reason | handlers must catch everything |
| No fallback graph, no silent degradation | a broken config must look broken | more visible errors during setup |
| Map-reduce planning | the catalog doesn't fit one prompt; cheap models narrow, the strong one writes | 5–20 LLM calls per compile |
| Embeddings + LLM router | embeddings: cheap recall; router: precision | two things to keep in sync (the sidecar) |
| Validate + repair in the same conversation | the model sees its own mistake and the rule | up to 3× the reduce cost |
| Sections above 25 nodes | output budget; one section's mistake doesn't re-emit the others | outline can misjudge (handled by re-planning) |
| Append-only versions | runs reference exact graphs | storage |
| Separate Node worker for pieces | run real Activepieces code unmodified, MIT-licensed | a second language and queue |
| `workflow.patched` for behaviour changes | in-flight runs replay correctly | old branches stay in the code |

---

## 6. Data shapes

* **Graph node** (`domain.GraphNode`, stored in `workflow_versions.nodes` JSON): `{key, type, name, role, model, dependsOn[], config{…, __credentialId?, _position?}}`.
* **Run:** `runs(id, workflow_id, workflow_version_id, number, status queued|running|paused|succeeded|failed|canceled, trigger, input, steps_done/total, current_step, tokens, cost_usd, error, langfuse_trace_id, cancel_signaled_at, queued/started/finished_at)`.
* **Per node:** `run_agents(id = stable hash of run+key, status idle|running|succeeded|failed|blocked|waiting, summary)`. `blocked` doubles as "skipped".
* **Workflow input:** `{"run_id", "input", "pieces_task_queue", "max_parallel"}`.
* **Activity results:** `RunNodeResult{output, gate_open, failed, error}`.

---

## 7. Implementation patterns

* **Go:** services take `Deps` (repos, clock, logger); domain errors (`domain.NotFound`, `Upstream`, `Conflict`) map to HTTP codes in one place; pure functions (`capFairly`, `rankPieceClusters`, `validateGraph`, `dueAt`) are unit-tested without a DB or model.
* **Python:** `@dataclass` activity payloads; `plan.py` pure and IO-free; workflow imports through `workflow.unsafe.imports_passed_through()` with **absolute** imports (a relative import ran the whole node stack inside the sandbox, see the comment in `workflow.py`).
* **TypeScript:** generated JSON catalogs, one translation module (`builder-graph.ts`) between React Flow and the API shape.

---

## 8. Security

* Basic auth in `apps/web/middleware.ts`, API bearer token (`AGENTLY_API_TOKEN`).
* Credentials sealed with AES-256-GCM; secrets never returned by the API (`summarize` lists field names only).
* `tool.db` uses a separate `TOOL_DB_URL`, never the platform database. `tool.code` runs in a subprocess sandbox.
* **Gaps:** webhooks unauthenticated and unsigned; single-tenant (one workspace); OAuth `state` kept in memory.

---

## 9. How to extend it

* **New built-in node:** add to `packages/nodes/catalog/builtin.json` (config, outputs), a handler with `@handles("type")` in `nodes.py`, a palette entry in `node-catalog.ts`, run `node packages/nodes/build-web.mjs`, add a test.
* **New hand-written integration:** add it to a cluster file; `_integration` executes the declared request; no Python needed.
* **New validator rule:** add to `validateGraph`; the repair loop enforces it automatically; add a case in `planner_test.go`.
* **New run behaviour:** guard it with a new `workflow.patched` id, and add a replay test.

---

## 10. Tests and evals

* **Go** (`cd apps/api && go test ./...`): planner (sections, capFairly, cache), router, embeddings ranking, refs, preflight, scheduler (unit + integration), secretbox.
* **Reasoner** (`cd apps/reasoner && .venv/bin/python -m unittest discover -s tests`): engine/plan logic, dynamic nodes, credentials, pieces, LLM, and `test_workflow_temporal.py` on a real Temporal dev server (parallel cap, branches, gates, fail-fast, loops, resume, cancel, and replay of an old sequential history). `test_cancel_db.py` needs `AGENTLY_TEST_DATABASE_URL` (a database migrated like compose); otherwise it skips. Two `HttpResilienceTest` cases need a real database and error without one.
* **Pieces worker:** `npm test` in `apps/pieces-worker`.
* **Planner eval:** `go run ./cmd/planeval`: recall of the prefilter vs the router on golden prompts.

---

## 11. Running it

Apex shares Agently's Docker containers but uses its own database, `dagly`. Only one of the two stacks runs at a time (same ports).

```bash
cd ~/projects/DAGly && DATABASE_URL=postgres://agently:agently@localhost:5433/dagly COMPOSE_PROJECT_NAME=agently pnpm agently
```

* Web :3000, API :8090, Temporal UI :8080, Langfuse :3001.
* The reasoner venv needs Python 3.11+ (system `python3` is 3.9).
* Missing embeddings sidecar: `cd apps/pieces-worker && npm run gen:embeddings`.
* New migration on an existing DB: `docker exec -i agently-postgres psql -U agently -d dagly < packages/db/migrations/00XX_name.sql`.

---

## 12. Interview prep

### 12.1 Likely questions

* **"Why Temporal and not a queue + workers?"** Per-node durability and replay without writing a state machine; retries, timeouts and history for free; the workflow is ordinary code.
* **"How do you keep workflow code deterministic?"** No IO, clock or randomness in workflow code; graph comes via an activity; config via workflow input; changes behind `workflow.patched`; a replay test with a recorded history.
* **"How do you stop the model inventing things?"** Closed type list, declared outputs, mechanical validation of structure and references, verbatim errors back to the model, at most 2 repairs, otherwise an error. Never a default graph.
* **"Big graphs?"** Outline call sizes it; above 25 nodes, one call per section with the accumulated graph as context; overflow or timeout → re-plan.
* **"How does parallel execution stay deterministic?"** Each node is a coroutine waiting on events; Temporal replays activity completions in history order, so the same schedule reappears.
* **"What happens on cancel?"** §2.5: a relayed Temporal cancel, a cleanup activity, ABANDON cancellation, guarded DB writes.

### 12.2 War stories

1. **Alphabetical truncation** (`capFairly`): the map phase sorted all ids and cut at 32, silently dropping everything late in the alphabet. Fixed with round-robin by relevance.
2. **Silent map failures:** a failed cluster was dropped; it was usually the one the user named. Now the compile fails with the reason.
3. **Lexical prescreen at 67% recall:** "spreadsheet" never found google-sheets. Replaced by embeddings + router.
4. **Fake success:** a fallback graph made a broken install look healthy. Removed.
5. **Report dropping sections:** the report kept only some upstream outputs; now it includes every section in order (`_compose_report`).
6. **Sibling nodes sharing a DB row** under parallel execution; fixed with unique stable ids.
7. **429 storms:** six parallel arXiv/Semantic Scholar calls; fixed with per-host pacing and `Retry-After`.
8. **Cancel that didn't cancel:** the workflow kept running and overwrote `canceled`. The first fix hung a test: a `TRY_CANCEL` request raced the activity's own completion (`ACTIVITY_UNKNOWN`). Switching to `ABANDON` fixed it.

### 12.3 At 100× scale

* Dispatcher polling → `LISTEN/NOTIFY` or the API starting workflows directly.
* Huge graphs → child workflows per section or continue-as-new (history limits).
* Scheduler and poller → leader election or Temporal Schedules.
* Plan cache → shared (Redis) keyed by prompt hash.
* Embeddings → pgvector or an ANN index past ~100k vectors.

### 12.4 Weak spots to own

Builder save unvalidated; `Create` not transactional; webhooks unsigned; polling drops bursts; scheduler single-instance; web polls instead of SSE; Gmail token stored but unused; no OAuth for pieces; no per-node retry/timeout settings; nondeterministic compiles.

### 12.5 Drills (no AI help, each with a test)

1. Add a `validateGraph` rule: every node reachable from the trigger.
2. Run `graphProblems` in `SaveGraph`, returning 400 with the errors.
3. Wrap `Create`'s three writes in one transaction.
4. Make the webhook handler verify an HMAC header.
5. Add a per-node `timeoutSeconds` config read by the workflow (behind a patch).
6. Switch the run page from polling to the SSE stream.

---

## 13. Gotchas

* The API defaults to the `agently` database unless `DATABASE_URL` is exported.
* Compose needs `COMPOSE_PROJECT_NAME=agently` to reuse the `agently-*` containers.
* The embeddings sidecar must match `PLANNER_EMBED_MODEL`/`_DIMS`, or the API won't boot.
* Ollama without `num_ctx` truncates silently; the planner always sets it.
* Workflow imports must be absolute (`import reasoner.activities`), or the sandbox executes the node stack.
* Changing workflow logic without `workflow.patched` breaks replay of running workflows.
