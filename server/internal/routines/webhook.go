package routines

import (
	"bytes"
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
	"acorn/internal/outside"
	"acorn/internal/store"
)

// Webhook limits.
const (
	// WebhookRate is how many calls a routine takes per WebhookWindow.
	WebhookRate   = 30
	WebhookWindow = time.Minute
	// MaxWebhookBody is the largest request body read.
	MaxWebhookBody = 1 << 20
	// webhookContextBody is how much of the body the run sees.
	webhookContextBody = 16 << 10
	// signatureTolerance is how far a signed timestamp may be off.
	signatureTolerance = 5 * time.Minute
	// deliveryMemory is how long a webhook-id is remembered (retries of
	// one delivery start one run).
	deliveryMemory = 10 * time.Minute
)

// Webhook errors.
var (
	ErrUnauthorized = errors.New("the webhook key or signature is missing or wrong")
	ErrRoutineOff   = errors.New("the routine or this webhook is off")
)

// RateLimitError is returned when a routine had too many webhook calls.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("too many webhook calls; try again in %d seconds", int(e.RetryAfter.Seconds()+0.5))
}

// WebhookRequest is an incoming webhook call.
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

// Webhook handles a call of a webhook trigger. On success the run is
// queued (not finished). With ErrRoutineOff, a skipped run is recorded.
func (s *Service) Webhook(ctx context.Context, triggerID string, req WebhookRequest) (domain.RoutineRun, error) {
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	if err != nil || t.Type != domain.TriggerWebhook {
		return domain.RoutineRun{}, store.ErrNotFound
	}
	key, signing, err := s.store.TriggerSecrets(ctx, triggerID)
	if err != nil {
		return domain.RoutineRun{}, err
	}
	now := s.now()
	if !keyMatches(req.Header, key) && (signing == "" || verifySignature(signing, req.Header, req.Body, now) != nil) {
		return domain.RoutineRun{}, ErrUnauthorized
	}
	deliveryID := strings.TrimSpace(req.Header.Get("webhook-id"))
	if deliveryID != "" {
		if runID, ok := s.seenDelivery(triggerID+"/"+deliveryID, now); ok {
			if run, err := s.store.RoutineRun(ctx, runID); err == nil {
				return run, nil
			}
		}
	}
	if wait := s.allow(t.RoutineID, now); wait > 0 {
		return domain.RoutineRun{}, &RateLimitError{RetryAfter: wait}
	}

	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	r, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		return domain.RoutineRun{}, store.ErrNotFound
	}
	// Read the trigger again under the lock: it may have changed.
	if t, err = s.store.RoutineTrigger(ctx, triggerID); err != nil {
		return domain.RoutineRun{}, store.ErrNotFound
	}
	reqText, detail := webhookContext(ctx, t.RoutineID, req)
	run := domain.RoutineRun{Trigger: domain.TriggerWebhook, Detail: &detail, Context: reqText}
	if off := s.featureOff(ctx, r); !r.Enabled || t.Paused || off {
		reason := "A webhook call came while the routine was off."
		if off {
			reason = "A webhook call came while routines were turned off."
		} else if r.Enabled {
			reason = "A webhook call came while this webhook was paused."
		}
		return s.skip(ctx, r, &t, run, reason), ErrRoutineOff
	}
	run, err = s.fire(ctx, r, &t, run)
	if err != nil {
		return run, err
	}
	if deliveryID != "" {
		s.rememberDelivery(triggerID+"/"+deliveryID, run.ID, now)
	}
	return run, nil
}

// keyMatches checks Authorization: Bearer <key> and X-Acorn-Key.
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

// signingKey is the HMAC key of a Standard Webhooks secret ("whsec_" +
// base64). A secret that is not base64 is used as it is.
func signingKey(secret string) []byte {
	raw := strings.TrimPrefix(secret, "whsec_")
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) > 0 {
		return b
	}
	return []byte(secret)
}

// verifySignature checks a Standard Webhooks signature
// (webhook-id, webhook-timestamp, webhook-signature: "v1,<base64> …").
func verifySignature(secret string, h http.Header, body []byte, now time.Time) error {
	id, ts, sigs := h.Get("webhook-id"), h.Get("webhook-timestamp"), h.Get("webhook-signature")
	if id == "" || ts == "" || sigs == "" {
		return errors.New("no signature")
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64)
	if err != nil {
		return errors.New("bad timestamp")
	}
	at := time.Unix(sec, 0)
	if at.Before(now.Add(-signatureTolerance)) || at.After(now.Add(signatureTolerance)) {
		return errors.New("timestamp too far off")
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
			return nil
		}
	}
	return errors.New("signature does not match")
}

// SignWebhook makes a Standard Webhooks signature header value (tests and
// the docs' example).
func SignWebhook(secret, id string, ts time.Time, body []byte) string {
	mac := hmac.New(sha256.New, signingKey(secret))
	mac.Write([]byte(id + "." + strconv.FormatInt(ts.Unix(), 10) + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// allow counts a call against the routine's limit. It returns how long to
// wait when the limit is reached.
func (s *Service) allow(routineID string, now time.Time) time.Duration {
	s.limMu.Lock()
	defer s.limMu.Unlock()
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

func (s *Service) seenDelivery(key string, now time.Time) (string, bool) {
	s.limMu.Lock()
	defer s.limMu.Unlock()
	for k, v := range s.seenHook {
		if now.Sub(v.at) > deliveryMemory {
			delete(s.seenHook, k)
		}
	}
	v, ok := s.seenHook[key]
	return v.runID, ok
}

func (s *Service) rememberDelivery(key, runID string, now time.Time) {
	s.limMu.Lock()
	defer s.limMu.Unlock()
	s.seenHook[key] = seenDelivery{runID: runID, at: now}
}

// shownHeader reports whether a header goes to the run: the content type,
// the sender and event headers, never anything that may hold a secret.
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

// webhookContext writes the request for the run: method, query, the
// headers that matter and the body (JSON pretty-printed, cut to 16 KB).
// detail is a short line for the run history.
func webhookContext(ctx context.Context, routineID string, req WebhookRequest) (string, string) {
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
	body := req.Body
	switch {
	case len(bytes.TrimSpace(body)) == 0:
		kind = "No body"
		b.WriteString("\n(No body.)\n")
	case !utf8.Valid(body):
		kind = "Binary"
		fmt.Fprintf(&b, "\n(A binary body of %s, not shown.)\n", sizeText(len(body)))
	default:
		text := string(body)
		var pretty bytes.Buffer
		if json.Valid(body) && json.Indent(&pretty, bytes.TrimSpace(body), "", "  ") == nil {
			kind = "JSON"
			text = pretty.String()
		}
		cut := false
		if len(text) > webhookContextBody {
			text = cutUTF8(text, webhookContextBody)
			cut = true
		}
		b.WriteString("\n" + text + "\n")
		if cut {
			fmt.Fprintf(&b, "(The body was cut: %s in all, the first %s are shown.)\n", sizeText(len(body)), sizeText(webhookContextBody))
		}
	}
	detail := kind
	if kind != "No body" {
		detail += ", " + sizeText(len(body))
	}
	if ev := eventName(req.Header); ev != "" {
		detail = ev + " · " + detail
	}
	// The run's turn marks itself: nobody knows its id yet.
	return "The webhook request:\n" + outside.Wrap(ctx, outside.Source{Kind: "webhook", Label: "Webhook request"}, strings.TrimSpace(b.String())), detail
}

// eventName finds an event header such as X-GitHub-Event.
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

func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func sizeText(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
