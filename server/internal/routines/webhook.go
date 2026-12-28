package routines

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/outside"
	"acorn/internal/sourcetext"
	"acorn/internal/store"
)

const (
	WebhookRate        = 30
	WebhookWindow      = time.Minute
	MaxWebhookBody     = 1 << 20
	webhookContextBody = 16 << 10
	signatureTolerance = 5 * time.Minute
	deliveryMemory     = 10 * time.Minute
)

var (
	ErrUnauthorized = errors.New("the webhook key or signature is missing or wrong")
	ErrRoutineOff   = errors.New("the routine or this webhook is off")
)

type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("too many webhook calls; try again in %d seconds", int(e.RetryAfter.Seconds()+0.5))
}

type WebhookRequest struct {
	Method   string
	Path     string
	RawQuery string
	Header   http.Header
	Body     []byte
}

type seenDelivery struct {
	runID string
	at    time.Time
}

func (s *Service) Webhook(ctx context.Context, triggerID string, req WebhookRequest) (domain.RoutineRun, error) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	if err != nil || t.Type != domain.TriggerWebhook {
		return domain.RoutineRun{}, store.ErrNotFound
	}
	key, signing, err := s.store.TriggerSecrets(ctx, triggerID)
	if err != nil {
		return domain.RoutineRun{}, err
	}
	now := s.now()
	if !keyMatches(req.Header, key) && (signing == "" || !signatureMatches(signing, req.Header, req.Body, now)) {
		return domain.RoutineRun{}, ErrUnauthorized
	}
	deliveryID := strings.TrimSpace(req.Header.Get("webhook-id"))
	if deliveryID != "" {
		if runID, ok := s.seenDeliveryLocked(triggerID+"/"+deliveryID, now); ok {
			if run, err := s.store.RoutineRun(ctx, runID); err == nil {
				return run, nil
			}
		}
	}
	if wait := s.allowLocked(t.RoutineID, now); wait > 0 {
		return domain.RoutineRun{}, &RateLimitError{RetryAfter: wait}
	}
	r, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		return domain.RoutineRun{}, store.ErrNotFound
	}
	reqText, detail := webhookContext(ctx, req)
	run := domain.RoutineRun{Trigger: domain.TriggerWebhook, Detail: &detail, Context: reqText}
	if off := s.featureOff(ctx, r); !r.Enabled || t.Paused || off {
		reason := "A webhook call came while the routine was off."
		if off {
			reason = "A webhook call came while routines were turned off."
		} else if r.Enabled {
			reason = "A webhook call came while this webhook was paused."
		}
		run = skipped(r, run, t.ID, reason, now)
		if err := s.store.CreateRoutineRun(ctx, run); err != nil {
			s.log.Error("routines: record skipped run", "routine", r.ID, "err", err)
		} else {
			s.bus.Publish(events.TypeRoutineRun, run)
		}
		return run, ErrRoutineOff
	}
	run, err = s.fireLocked(ctx, r, run, &t, effects{})
	if err != nil {
		return run, err
	}
	if deliveryID != "" {
		s.seenHook[triggerID+"/"+deliveryID] = seenDelivery{runID: run.ID, at: now}
	}
	return run, nil
}

func keyMatches(h http.Header, key string) bool {
	if key == "" {
		return false
	}
	var got []string
	if a := strings.TrimSpace(h.Get("Authorization")); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		got = append(got, strings.TrimSpace(a[7:]))
	}
	if k := strings.TrimSpace(h.Get("X-Acorn-Key")); k != "" {
		got = append(got, k)
	}
	for _, g := range got {
		if subtle.ConstantTimeCompare([]byte(g), []byte(key)) == 1 {
			return true
		}
	}
	return false
}

func signingKey(secret string) []byte {
	raw := strings.TrimPrefix(secret, "whsec_")
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) > 0 {
		return b
	}
	return []byte(secret)
}

func signatureMatches(secret string, h http.Header, body []byte, now time.Time) bool {
	id, ts, sigs := h.Get("webhook-id"), h.Get("webhook-timestamp"), h.Get("webhook-signature")
	if id == "" || ts == "" || sigs == "" {
		return false
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64)
	if err != nil {
		return false
	}
	at := time.Unix(sec, 0)
	if at.Before(now.Add(-signatureTolerance)) || at.After(now.Add(signatureTolerance)) {
		return false
	}
	mac := hmac.New(sha256.New, signingKey(secret))
	mac.Write([]byte(id + "." + strings.TrimSpace(ts) + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, part := range strings.Fields(sigs) {
		v, sig, ok := strings.Cut(part, ",")
		if !ok || v != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

func (s *Service) allowLocked(routineID string, now time.Time) time.Duration {
	cut := now.Add(-WebhookWindow)
	calls := s.limits[routineID]
	i := 0
	for i < len(calls) && !calls[i].After(cut) {
		i++
	}
	calls = calls[i:]
	if len(calls) >= WebhookRate {
		s.limits[routineID] = calls
		wait := calls[0].Add(WebhookWindow).Sub(now)
		if wait < time.Second {
			wait = time.Second
		}
		return wait
	}
	s.limits[routineID] = append(calls, now)
	return 0
}

func (s *Service) seenDeliveryLocked(key string, now time.Time) (string, bool) {
	for k, v := range s.seenHook {
		if now.Sub(v.at) > deliveryMemory {
			delete(s.seenHook, k)
		}
	}
	v, ok := s.seenHook[key]
	return v.runID, ok
}

func shownHeader(name string) bool {
	n := strings.ToLower(name)
	for _, bad := range []string{"auth", "key", "token", "secret", "signature", "cookie", "password", "session", "x-forwarded", "x-real-ip"} {
		if strings.Contains(n, bad) {
			return false
		}
	}
	switch n {
	case "content-type", "user-agent", "webhook-id", "webhook-timestamp":
		return true
	}
	return strings.HasPrefix(n, "x-")
}

func webhookContext(ctx context.Context, req WebhookRequest) (string, string) {
	var b strings.Builder
	line := req.Method + " " + req.Path
	if q := shownQuery(req.RawQuery); q != "" {
		line += "?" + q
	}
	b.WriteString(line + "\n")
	var names []string
	for k := range req.Header {
		if shownHeader(k) {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		b.WriteString(k + ": " + domain.Truncate(strings.Join(req.Header.Values(k), ", "), 300) + "\n")
	}
	kind := "Text"
	size := sourcetext.Size(int64(len(req.Body)))
	switch text := string(req.Body); {
	case strings.TrimSpace(text) == "":
		kind = "No body"
		b.WriteString("\n(No body.)\n")
	case !utf8.ValidString(text):
		kind = "Binary"
		fmt.Fprintf(&b, "\n(A binary body of %s, not shown.)\n", size)
	default:
		if json.Valid(req.Body) {
			kind = "JSON"
			text = sourcetext.JSON(text)
		}
		shown := sourcetext.Cut(text, webhookContextBody)
		b.WriteString("\n" + shown + "\n")
		if shown != text {
			fmt.Fprintf(&b, "(The body was cut: %s in all, the first %s are shown.)\n", size, sourcetext.Size(webhookContextBody))
		}
	}
	detail := kind
	if kind != "No body" {
		detail += ", " + size
	}
	if ev := eventName(req.Header); ev != "" {
		detail = ev + " · " + detail
	}
	return "The webhook request:\n" + outside.FenceWithoutMark("Webhook request", strings.TrimSpace(b.String())), detail
}

func eventName(h http.Header) string {
	for k, v := range h {
		n := strings.ToLower(k)
		if strings.HasPrefix(n, "x-") && strings.HasSuffix(n, "-event") && len(v) > 0 {
			return domain.Truncate(v[0], 40)
		}
	}
	return ""
}

func shownQuery(raw string) string {
	if raw == "" {
		return ""
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	for k := range q {
		if !shownHeader("x-" + k) {
			delete(q, k)
		}
	}
	return q.Encode()
}
