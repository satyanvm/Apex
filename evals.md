# Evaluating the planner

How we measure whether the prompt → workflow planner works: what the system does,
what each number means, how to run it, and what the latest run found.

Last updated 2026-11-13, from branch `planner-eval`. Paths are relative to the repo root.

## 1. What is being evaluated

A user types a request. The API turns it into a graph of typed nodes, and the engine runs that graph.

```text
request
  │
  ├─ prefilter   embeddings rank ~700 clusters, keep the top 100        piecesembed.go
  ├─ router      one small-model call picks up to 16 clusters           piecesrouter.go
  ├─ map         one small-model call per cluster picks exact nodes     planner.go (mapPhase)
  ├─ reduce      big model outlines, writes the graph, repairs it       planner.go, planner_sections.go
  │
  ▼
saved workflow ──► Temporal ──► reasoner runs each node ──► pieces-worker for pieces.* nodes
```

Terms used below:

- **Cluster:** one service or capability area, such as `pieces.stripe` or hand-written `communication`.
- **Node:** one action or trigger inside a cluster, such as `pieces.stripe.new_payment`.
- **Built-in nodes:** the 15 core nodes (`trigger.*`, `agent.llm`, `tool.http`, `logic.*`, `output.*`).
  They skip retrieval and always go to the big model.
- **Hand-written nodes:** defined in `packages/nodes/catalog/`.
- **Pieces nodes:** generated from Activepieces, in `packages/nodes/pieces/index.json`.
- **Big model context:** what the reduce model is given, from `reduceSystemPrompt` in
  `apps/api/internal/services/planner.go`: the graph rules, built-in schemas and map-selected schemas.

The prompts are written by us and are not editable by end users.

Models come from `.env`:

| Role | Env var | Current model |
|---|---|---|
| Router and map | `PLANNER_MAP_MODEL` | `gemini-3.1-flash-lite` |
| Outline and reduce | `PLANNER_MODEL` | `gemini-3.5-flash` |
| Judge (eval only) | `-judge-model` flag | `gemini-3.1-pro-preview` |

## 2. What the eval does not cover

**`planeval` never runs a graph.** It checks the graph the planner wrote, not what happens when
that graph executes. Credentials and third-party APIs are not exercised.

So a graph can score well and still fail at run time. The piece-trigger bug in section 8 is an example.

Other tests cover the engine separately:

| Area | Command | Covers |
|---|---|---|
| Go API and planner logic | `cd apps/api && go test ./...` | Validation, catalog, handlers, eval scoring |
| Reasoner | `cd apps/reasoner/tests && ../.venv/bin/python -m unittest` | Node execution and templating |
| Pieces worker | `cd apps/pieces-worker && npm run build && npm test` | Running Activepieces actions |

## 3. The golden set

The golden set is a list of test prompts with the correct answer written down. It lives in
`apps/api/cmd/planeval/golden/cases.yaml`.

There are 65 prompts and 137 slots. A **slot** is one capability a correct workflow needs:

```yaml
- id: github-issue-sheet
  prompt: "add a row to my spreadsheet whenever a new github issue is opened"
  split: dev
  trigger: event
  slots:
    - name: issue
      any_of: [github.listIssues, pieces.github.trigger_issues]
    - name: row
      any_of: [pieces.google-sheets.insert_row, ...]
  order: [[issue, row]]
```

| Field | Meaning |
|---|---|
| `any_of` | Any of these nodes satisfies the slot |
| `fallback` | Also works, but counted apart because it usually means retrieval missed the real node |
| `order` | The first slot must be upstream of the second |
| `trigger` | `manual`, `schedule`, `event` or `any`; `event` also accepts a polling schedule |
| `forbid` | These nodes must not appear |
| `split` | `dev` or `holdout` |

**The 44/21 split:** 44 prompts are `dev`, which we look at and tune against. 21 are `holdout`
(every third prompt), which we keep unseen. If we tune prompts until dev improves, dev stops being
a fair test. Run holdout rarely, such as before a release, and never tune against its failures.

**Known weakness:** the labels were drafted with regexes and have not been reviewed by a person.
Some `any_of` lists are too wide, such as trigger and action nodes in the same SMS slot.

## 4. What gets measured

### Recall at each stage

For each slot that depends on retrieval: did the right node survive this stage?

- **Cumulative:** survived every stage so far.
- **Conditional:** of the slots that reached this stage, how many survived it. This shows which
  stage is losing them.

### recall@k

Of the slots we need, how many had their cluster in the top k?

We save the full ranking, so any k is a count over stored data, with no model call. That lets us
tune `routerPrefilterTop` and `PLANNER_MAX_CLUSTERS` for free. It only shows that a cluster reached
the next stage's list, not that the next stage would have picked it.

### Precision

Of the nodes sent to the big model, how many ended up in the graph? Reported with the tokens spent
on unused schemas, since low precision only matters if it costs something.

### Graph checks (free and exact)

- Each slot satisfied, satisfied by fallback, or missed.
- `order` and `forbid` rules hold.
- The trigger matches the kind the prompt implies.
- `golden checks passed` requires all of the above.

### Judge (an LLM reads the final graph)

The judge gets the request, schedule, default inputs, graph, and schemas of the nodes used. It answers:

| Field | Question |
|---|---|
| `requirements[].met` | Is each thing the user asked for done? |
| `trigger_correct` | Does it start the way the request implies? |
| `data_flows` | Does each step get real data, and does the output carry the result? |
| `fields_valid` | Does each `{{outputs.key.field}}` name a listed field? |
| `minimal` | Is every node useful? Reported only; never fails a graph |

`overall` is computed in code (`verdict()` in `cmd/planeval/judge.go`): it passes only when every
requirement is met and `trigger_correct`, `data_flows` and `fields_valid` are all true.

The judge has not been checked against human-labelled graphs, so treat its score as an estimate.

## 5. Running it

Run from `apps/api`. Needs Postgres, Ollama for embeddings, and `GEMINI_API_KEY`.

```bash
go run ./cmd/planeval -stages prefilter
go run ./cmd/planeval -stages retrieval
go run ./cmd/planeval -stages all -no-judge -budget-usd 2
go run ./cmd/planeval -stages all -budget-usd 3 -note "what changed"
go run ./cmd/planeval -stages all -cache replay
```

In order: embeddings only (free, no Gemini calls), retrieval only (cheap), full pipeline without the judge, full pipeline with the judge,
and a free replay that fails on any cache miss.

| Flag | Use |
|---|---|
| `-stages prefilter\|retrieval\|all` | Stop after the embedding prefilter, before reduce, or run everything |
| `-split dev\|holdout\|all` | Which prompts |
| `-cases a,b` | Only these case ids |
| `-samples n` | Independent answers per case, to measure flakiness |
| `-cache record\|replay\|refresh` | See section 6 |
| `-budget-usd` | Stops starting new cases at this spend |
| `-judge-model`, `-no-judge` | Pick or skip the judge |
| `-v` | Print every missed slot |

## 6. The cache

Every eval model response is stored in `plan_eval_llm_cache`, keyed on a hash of the model, max
tokens, sample number, system prompt and messages. **Only the eval uses it; production planning
never does.**

If the exact input was seen before, the stored answer is returned and no model is called, so that
call costs $0. The big model cost was paid once, the first time. A full replay is free for that reason.

Changing one stage only pays for that stage and anything downstream of it:

| You change | You pay for |
|---|---|
| Scoring or report code | Nothing |
| Judge prompt | Judge only |
| Reduce prompt | Outline, reduce and judge |
| Router prompt or the catalog | Most stages |

| Mode | Behaviour |
|---|---|
| `record` | Use the cache, call the model on a miss, store the answer |
| `replay` | Cache only; a miss is an error |
| `refresh` | Ignore cached answers, re-call, overwrite; use it to detect provider drift |

Failed calls are not cached.

## 7. Where results live

All in Postgres (database `dagly`, migration `packages/db/migrations/0015_planner_eval.sql`):

| Table | Contents |
|---|---|
| `plan_eval_runs` | One row per run: config, git SHA, catalog and golden hashes, cost, summary |
| `plan_eval_results` | One row per case: trace, score, judge verdict, cost |
| `plan_eval_llm_cache` | The response cache |
| `plan_traces` | One row per real production plan |

Only compare two runs if their `catalog_hash` and `golden_hash` match, or you know why they differ.

## 8. Latest results

Dev split, 44 cases, 1 sample, all answered. Expect about ±3 points of noise on recall from one sample.

### Retrieval and graph

| Stage | Cumulative | Conditional |
|---|---|---|
| Prefilter | 80/84 (95.2%) | 95.2% |
| Router | 78/84 (92.9%) | 97.5% |
| Map | 77/84 (91.7%) | 98.7% |
| Final graph | 68/84 (81.0%) | 88.3% |

Retrieval is healthy. The largest loss is the big model not using nodes it was given.

| Prefilter k | 10 | 25 | 50 | 75 | 100 | 150 | 200 |
|---|---|---|---|---|---|---|---|
| Recall | 72.6% | 84.5% | 90.5% | 94.0% | 95.2% | 97.6% | 97.6% |

| Router k | 2 | 4 | 8 | 12 | 16 |
|---|---|---|---|---|---|
| Recall | 70.2% | 84.5% | 91.7% | 91.7% | 92.9% |

- Precision: median 15.4%, with 1,209 unused schema tokens at p50 and 2,847 at p90.
- Graphs needing a repair round: 11.4%.
- Golden checks passed: 31/44 (70.5%).

### Judge: 28/44 passed (63.6%)

This is `gemini-3.1-pro-preview`. It combines two runs: 28 cases from the full run
`20261108-112117-5b2be64`, and 16 re-judged in `20261108-112754-5b2be64` after a bug that hid
default inputs from the judge.

The 16 failures:

| Reason | Cases | Which |
|---|---|---|
| Bad reference to a piece trigger's output | 8 | calendar-notion-notes, calendar-sms-reminder, form-sheet-slack, github-issue-sheet, payment-failure-chat, salesforce-lead-slack, shopify-seven-apps, stripe-mailchimp-sms |
| Wrong trigger (and not in the row above) | 5 | booking-invoice, crm-deal, shopify-sheet-whatsapp, subscription-quickbooks, zendesk-translate |
| Other | 3 | dropbox-s3-copy and youtube-tweet use a fixed input rather than finding new items; linkedin-company never wires its result to the output |

`calendar-sms-reminder` also has a wrong trigger; it is counted once, in the first row.

### Which model should judge

| Model | Cost for 44 cases | Wrong triggers flagged | Bad trigger references flagged |
|---|---|---|---|
| `gemini-3.1-pro-preview` | $0.92 | 6 | 8 |
| `gemini-3.5-flash` | $0.49 | 1 | 0 |
| `gemini-3.1-flash-lite` | $0.03 | 2 | 0 |

The two cheaper models passed almost everything (42/44 and 40/44) and missed the real defects, so
their scores can't be trusted. About 74% of pro's cost is thinking tokens.

Use it this way: `-no-judge` while iterating, and pro only for a milestone run. The trigger and
reference checks can move into code, which would make them free and exact.

Total eval spend so far: $4.93.

### Made-up picks (2026-11-13, free replay of the baseline)

A pick is "made up" when the model names something that was not in what it was shown; the
code drops it. Now counted in the trace (`RouterInvented`, `MapInvented`) and printed by every run.

| Stage | Made-up / named | Cases affected |
|---|---|---|
| Router | 1/301 (0.3%) | 1/44 |
| Map | 2/435 (0.5%) | 1/44 |

Both are near-misses rather than inventions: the router named the built-in `loop`, and the
Gravity Forms map call named real Sheets and Slack ids from other clusters. No reason to change
models on this evidence.

### Prompt split (2026-11-13, `-stages prefilter`)

`PLANNER_SPLIT=on` adds one call that rewrites the request as steps in catalog vocabulary; each
step is embedded and the rankings are merged round-robin with the whole prompt's
(`piecessplit.go`). Measured on the embedding stage only, because the Gemini credits ran out; the
split call ran on local `ollama/qwen3:8b`. Runs `20261113-075145` (off) and `20261113-075221` (on).

| Split | recall@10 | @25 | @50 | @100 |
|---|---|---|---|---|
| Off | 72.6% | 84.5% | 90.5% | 95.2% |
| On, min steps 1 | **83.3%** | **90.5%** | **98.8%** | **100%** |
| On, min steps 2 | 83.3% | 89.3% | 98.8% | 100% |
| On, min steps 3 | 78.6% | 86.9% | 95.2% | 98.8% |
| On, min steps 4 | 77.4% | 85.7% | 94.0% | 97.6% |

Rows for 2–4 are simulated from the two runs (a case uses the split only if it had that many
steps). Steps per case: 1 (6 cases), 2 (22), 3 (9), 4+ (7). Most gain comes from 2-step prompts
(`site-down-push` 347 → 5, `qr-from-link` 68 → 4) and from the rewrite itself ("text me" → SMS
141 → 3; `zendesk-translate`, one step, 46 → 23). So the default minimum is 1.

Two slots got worse but stayed in the top 100 (`hn-digest-email` 16 → 50,
`stackexchange-email` 21 → 35): round-robin gives the whole prompt fewer slots.

Not yet measured: the router and map with the split on, the split on `gemini-3.1-flash-lite`,
and the final graph. Run `PLANNER_SPLIT=on go run ./cmd/planeval -stages retrieval` once credits
are back before turning it on by default.

## 9. Open bugs the eval found

1. **Piece triggers have no `result` output.** The reduce prompt says every `pieces.*` node exposes
   `result`, but only actions do. `piecesindex.go` advertises it for actions only, and
   `record_piece_result` in `apps/reasoner/reasoner/activities.py` stores a trigger's event as is.
   All 8 graphs that used a piece trigger reference `.result`, and `render` raises
   `template reference not found` for an unknown reference, so these runs should fail. This comes
   from reading the code; no such run has been executed. The validator misses it because triggers
   declare no outputs, and it skips nodes with none.
2. **The reduce prompt steers away from event triggers.** Its graph rules say `trigger.schedule`,
   else `trigger.manual`, and never mention piece triggers. Event requests come back manual, often
   with invented sample data in `defaultInput` such as a fake ticket.
3. **Prefilter misses.** "text me" ranked the SMS piece at 141. Reddit, Airtable and UptimeRobot
   also fell past the cut in some prompts. The prompt split fixes all of these at the prefilter
   (section 8); not yet confirmed through the router.

## 10. Not built yet

- A way to run generated graphs against mock services (section 2).
- Human labels for 20 to 30 graphs, to measure the judge's accuracy.
- Oracle mode: give reduce the perfect nodes, to separate retrieval loss from authoring loss.
- A `compare` command to diff two runs.
- A missing-capability field in reduce output, with knockout tests.
- A dead-node check for catalog nodes that are never selected.
- A holdout run.
