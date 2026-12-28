package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"acorn/eval/month"
)

type profile struct {
	Name   string           `json:"name"`
	Brief  []string         `json:"brief"`
	Bot    map[string]any   `json:"bot"`
	Grants []string         `json:"grants"`
	Calls  []profileCall    `json:"calls"`
	Stores []profileStoreAt `json:"stores"`
}

type profileCall struct {
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body"`
}

type profileStoreAt struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func loadProfile(path string, s *month.Script) (*profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for _, n := range s.Names() {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(n) + `\b`).Match(raw) {
			return nil, fmt.Errorf("the profile %s knows a name of the script: it would be made for the test", path)
		}
	}
	p := &profile{}
	if err := json.Unmarshal(raw, p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

func fill(v any, vars map[string]string) any {
	return mapText(v, func(s string) string {
		for k, x := range vars {
			s = strings.ReplaceAll(s, "{{"+k+"}}", x)
		}
		return s
	})
}

func mapText(v any, change func(string) string) any {
	switch x := v.(type) {
	case string:
		return change(x)
	case map[string]any:
		out := map[string]any{}
		for k, y := range x {
			out[k] = mapText(y, change)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = mapText(y, change)
		}
		return out
	}
	return v
}
