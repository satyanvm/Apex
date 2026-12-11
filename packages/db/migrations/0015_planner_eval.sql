-- Planner evaluation: runs of cmd/planeval, their per-case results, the model
-- response cache that makes reruns free, and a trace of every real compile.

CREATE TABLE IF NOT EXISTS plan_eval_llm_cache (
  key             text PRIMARY KEY,
  model           text NOT NULL,
  response        text NOT NULL,
  input_tokens    integer NOT NULL DEFAULT 0,
  output_tokens   integer NOT NULL DEFAULT 0,
  thinking_tokens integer NOT NULL DEFAULT 0,
  created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS plan_eval_runs (
  id            text PRIMARY KEY,
  started_at    timestamptz NOT NULL DEFAULT now(),
  finished_at   timestamptz,
  git_sha       text NOT NULL,
  git_dirty     boolean NOT NULL,
  stages        text NOT NULL,
  samples       integer NOT NULL,
  cache_mode    text NOT NULL,
  config        jsonb NOT NULL,
  catalog_hash  text NOT NULL,
  golden_hash   text NOT NULL,
  budget_usd    numeric NOT NULL,
  cost_usd      numeric NOT NULL DEFAULT 0,
  stopped_early boolean NOT NULL DEFAULT false,
  note          text NOT NULL DEFAULT '',
  summary       jsonb
);

CREATE TABLE IF NOT EXISTS plan_eval_results (
  run_id   text NOT NULL REFERENCES plan_eval_runs(id) ON DELETE CASCADE,
  case_id  text NOT NULL,
  sample   integer NOT NULL,
  split    text NOT NULL,
  prompt   text NOT NULL,
  error    text NOT NULL DEFAULT '',
  score    jsonb,
  judge    jsonb,
  trace    jsonb NOT NULL,
  cost_usd numeric NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, case_id, sample)
);

CREATE TABLE IF NOT EXISTS plan_traces (
  id             bigserial PRIMARY KEY,
  created_at     timestamptz NOT NULL DEFAULT now(),
  prompt         text NOT NULL,
  error          text NOT NULL DEFAULT '',
  selected_count integer NOT NULL,
  used_count     integer NOT NULL,
  used_not_sent  text[] NOT NULL DEFAULT '{}',
  trace          jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS plan_traces_created_at_idx ON plan_traces (created_at DESC);
