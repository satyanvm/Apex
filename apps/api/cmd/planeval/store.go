package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/agently/api/internal/services"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgCache is the response cache, in Postgres so it outlives any one checkout.
type pgCache struct {
	pool *pgxpool.Pool
	mode string // record | replay | refresh
}

func (c *pgCache) Get(ctx context.Context, key string) (services.LLMCacheEntry, bool, error) {
	var e services.LLMCacheEntry
	if c.mode == "refresh" {
		return e, false, nil
	}
	err := c.pool.QueryRow(ctx, `SELECT response, input_tokens, output_tokens, thinking_tokens
		FROM plan_eval_llm_cache WHERE key = $1`, key).Scan(&e.Response, &e.InputTokens, &e.OutputTokens, &e.ThinkingTokens)
	if errors.Is(err, pgx.ErrNoRows) {
		if c.mode == "replay" {
			return e, false, errors.New("miss in replay mode (no model calls allowed)")
		}
		return e, false, nil
	}
	return e, err == nil, err
}

func (c *pgCache) Put(ctx context.Context, key, model string, e services.LLMCacheEntry) error {
	_, err := c.pool.Exec(ctx, `INSERT INTO plan_eval_llm_cache (key, model, response, input_tokens, output_tokens, thinking_tokens)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (key) DO UPDATE SET response = $3, input_tokens = $4, output_tokens = $5, thinking_tokens = $6, created_at = now()`,
		key, model, e.Response, e.InputTokens, e.OutputTokens, e.ThinkingTokens)
	return err
}

type runRow struct {
	ID, GitSHA, Stages, CacheMode, CatalogHash, GoldenHash, Note string
	GitDirty                                                     bool
	Samples                                                      int
	Config                                                       map[string]any
	BudgetUSD                                                    float64
}

func insertRun(ctx context.Context, pool *pgxpool.Pool, r runRow) error {
	cfg, err := json.Marshal(r.Config)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO plan_eval_runs
		(id, git_sha, git_dirty, stages, samples, cache_mode, config, catalog_hash, golden_hash, budget_usd, note)
		VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11)`,
		r.ID, r.GitSHA, r.GitDirty, r.Stages, r.Samples, r.CacheMode, string(cfg), r.CatalogHash, r.GoldenHash, r.BudgetUSD, r.Note)
	return err
}

func insertResult(ctx context.Context, pool *pgxpool.Pool, runID string, c goldenCase, res *result) error {
	trace, err := json.Marshal(res.Trace)
	if err != nil {
		return fmt.Errorf("marshal trace: %w", err)
	}
	var score, verdict *string
	if res.Score != nil {
		b, _ := json.Marshal(res.Score)
		s := string(b)
		score = &s
	}
	if res.Judge != nil {
		b, _ := json.Marshal(res.Judge)
		s := string(b)
		verdict = &s
	}
	_, err = pool.Exec(ctx, `INSERT INTO plan_eval_results (run_id, case_id, sample, split, prompt, error, score, judge, trace, cost_usd)
		VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9::jsonb,$10)`,
		runID, c.ID, res.Sample, c.Split, c.Prompt, res.Error, score, verdict, string(trace), res.CostUSD)
	return err
}

func finishRun(ctx context.Context, pool *pgxpool.Pool, id string, cost float64, stopped bool, summary any) error {
	b, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `UPDATE plan_eval_runs SET finished_at = now(), cost_usd = $2, stopped_early = $3, summary = $4::jsonb WHERE id = $1`,
		id, cost, stopped, string(b))
	return err
}
