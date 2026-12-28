package sandbox

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
)

var notForBots = []string{"mcp", "plugin"}

func isForBots(name string) bool {
	return !slices.ContainsFunc(notForBots, func(p string) bool { return strings.HasPrefix(name, p) })
}

func forBots(file []byte) []byte {
	m, ok := object(file)
	if !ok || !slices.ContainsFunc(slices.Collect(maps.Keys(m)), func(k string) bool { return !isForBots(k) }) {
		return file
	}
	return encode(partForBots(m))
}

func partForBots(m map[string]any) map[string]any {
	m = maps.Clone(m)
	maps.DeleteFunc(m, func(k string, _ any) bool { return !isForBots(k) })
	return m
}

func encode(m map[string]any) []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(m)
	return bytes.TrimSpace(out.Bytes())
}

const maxToken = 64 << 10

func renewal(old, next []byte) (good []byte, all bool) {
	if len(bytes.TrimSpace(old)) == 0 || len(bytes.TrimSpace(next)) == 0 {
		return nil, false
	}
	was, isJSON := object(old)
	now, nextJSON := object(next)
	if !isJSON {
		if json.Valid(old) || json.Valid(next) {
			return nil, false
		}
		return next, true
	}
	if !nextJSON {
		return nil, false
	}
	merged, ok := renew(was, now)
	if !ok {
		return nil, false
	}
	all = reflect.DeepEqual(partForBots(merged), now)
	if reflect.DeepEqual(merged, was) {
		return old, all
	}
	return encode(merged), all
}

func object(b []byte) (map[string]any, bool) {
	if !json.Valid(b) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	err := d.Decode(&m)
	return m, err == nil && m != nil
}

func renew(old, next map[string]any) (map[string]any, bool) {
	out := map[string]any{}
	for k, v := range old {
		out[k] = v
		if !isForBots(k) {
			continue
		}
		switch v := v.(type) {
		case string:
			if n, _ := next[k].(string); v != "" && n == "" && isToken(k) {
				return nil, false
			}
		case map[string]any:
			n, _ := next[k].(map[string]any)
			m, ok := renew(v, n)
			if !ok {
				return nil, false
			}
			out[k] = m
		}
	}
	for k, n := range next {
		if isForBots(k) && renews(k, old[k], n) {
			out[k] = n
		}
	}
	return out, true
}

func isToken(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "token") || name == "access" || name == "refresh"
}

func renews(name string, was, now any) bool {
	lower := strings.ToLower(name)
	named := isToken(name) || strings.Contains(lower, "expir") || strings.Contains(lower, "refresh")
	switch now := now.(type) {
	case json.Number:
		_, same := was.(json.Number)
		return named && (same || was == nil)
	case string:
		old, same := was.(string)
		// Grok calls its token "key". For OpenCode that can be the name of an
		// environment variable, which is short.
		named = named || lower == "key" && len(old) >= 32 && len(now) >= 32
		return named && (same || was == nil) && now != "" && len(now) <= maxToken && !strings.Contains(now, "://")
	}
	return false
}
