package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/agently/api/internal/services"
	"gopkg.in/yaml.v3"
)

//go:embed golden/cases.yaml
var goldenRaw []byte

type slot struct {
	Name     string   `yaml:"name"`
	AnyOf    []string `yaml:"any_of"`
	Fallback []string `yaml:"fallback"`
}

type goldenCase struct {
	ID      string      `yaml:"id"`
	Prompt  string      `yaml:"prompt"`
	Split   string      `yaml:"split"`
	Trigger string      `yaml:"trigger"`
	Tags    []string    `yaml:"tags"`
	Slots   []slot      `yaml:"slots"`
	Order   [][2]string `yaml:"order"`
	Forbid  []string    `yaml:"forbid"`
}

func goldenHash() string {
	sum := sha256.Sum256(goldenRaw)
	return hex.EncodeToString(sum[:8])
}

// loadGolden parses the set and expands "pieces.x.*" wildcards. Every problem is
// returned at once, so a catalog regeneration shows the full damage in one pass.
func loadGolden(cat map[string]services.EvalNode) ([]goldenCase, []string) {
	var cases []goldenCase
	if err := yaml.Unmarshal(goldenRaw, &cases); err != nil {
		return nil, []string{err.Error()}
	}
	var errs []string
	expand := func(c, ids string, in []string) []string {
		var out []string
		for _, id := range in {
			if prefix, ok := strings.CutSuffix(id, "*"); ok {
				n := 0
				for known := range cat {
					if strings.HasPrefix(known, prefix) {
						out = append(out, known)
						n++
					}
				}
				if n == 0 {
					errs = append(errs, fmt.Sprintf("%s/%s: wildcard %s matches nothing", c, ids, id))
				}
				continue
			}
			if _, ok := cat[id]; !ok {
				errs = append(errs, fmt.Sprintf("%s/%s: unknown node %s", c, ids, id))
			}
			out = append(out, id)
		}
		return out
	}
	seen := map[string]bool{}
	for i := range cases {
		c := &cases[i]
		if seen[c.ID] {
			errs = append(errs, "duplicate case id "+c.ID)
		}
		seen[c.ID] = true
		if c.Split != "dev" && c.Split != "holdout" {
			errs = append(errs, c.ID+": split must be dev or holdout")
		}
		switch c.Trigger {
		case "manual", "schedule", "event", "any":
		default:
			errs = append(errs, c.ID+": bad trigger "+c.Trigger)
		}
		names := map[string]bool{}
		for j := range c.Slots {
			s := &c.Slots[j]
			names[s.Name] = true
			if len(s.AnyOf) == 0 {
				errs = append(errs, c.ID+"/"+s.Name+": empty any_of")
			}
			s.AnyOf = expand(c.ID, s.Name, s.AnyOf)
			s.Fallback = expand(c.ID, s.Name, s.Fallback)
		}
		for _, o := range c.Order {
			if !names[o[0]] || !names[o[1]] {
				errs = append(errs, fmt.Sprintf("%s: order %v names an unknown slot", c.ID, o))
			}
		}
		c.Forbid = expand(c.ID, "forbid", c.Forbid)
	}
	return cases, errs
}
