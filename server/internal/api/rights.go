package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

// What a paired device may do. This table is the only place that says which
// route a limited device may use. A route that is not in it needs every
// right, and a test fails until somebody has decided (TestEveryRouteHasRights).
//
// A device that may chat can ask a bot for anything; what bots may do is up
// to their permissions and approvals, and not to the device.
var routeRights = map[domain.Rights][]string{
	domain.RightsChat: {
		"GET /api/ws", "GET /api/features", "GET /api/addresses",
		// Itself only: see listDevices, deleteDevice and patchMe.
		"GET /api/devices", "DELETE /api/devices/{id}", "PATCH /api/devices/me",

		"GET /api/bots", "GET /api/bots/{id}", "GET /api/bots/{id}/commands", "GET /api/brains",
		"GET /api/groups", "GET /api/groups/{id}",
		"GET /api/chat-list", "PATCH /api/chat-list/chats/{id}", "PUT /api/chat-list/pins",
		"POST /api/chat-list/sections", "PATCH /api/chat-list/sections/{id}", "DELETE /api/chat-list/sections/{id}",

		"GET /api/threads/{id}/items", "GET /api/threads/{id}/export", "POST /api/threads/{id}/export", "POST /api/threads/{id}/messages", "POST /api/threads/{id}/cancel",
		"POST /api/threads/{id}/suggestion", "POST /api/threads/{id}/read", "POST /api/threads/{id}/unread",
		"DELETE /api/threads/{id}/queue/{itemId}", "PATCH /api/threads/{id}/queue/{itemId}", "PUT /api/threads/{id}/queue",
		"POST /api/threads/{id}/queue/{itemId}/send-now", "POST /api/threads/{id}/queue/{itemId}/steer",
		"GET /api/items/{id}", "POST /api/items/{id}/reactions", "DELETE /api/items/{id}/reactions",
		"POST /api/items/{id}/stop", "POST /api/items/{id}/retry", "POST /api/items/{id}/recovery",
		"POST /api/items/{id}/sign-in/dismiss", "GET /api/turn-settings",
		"POST /api/bots/{id}/session/fresh", "POST /api/bots/{id}/session/fresh/undo", "POST /api/bots/{id}/session/compact",
		"GET /api/bots/{id}/side", "POST /api/bots/{id}/side", "POST /api/side/{id}/move", "DELETE /api/side/{id}",
		"GET /api/search",
		// Files of a chat. The folders of the bots (/api/files) need every right.
		"POST /api/uploads", "GET /api/uploads/{id}",
		"GET /api/link-previews", "GET /api/link-previews/{key}/icon",

		"GET /api/tasks", "POST /api/tasks", "POST /api/tasks/stop", "GET /api/tasks/{id}",
		"POST /api/tasks/{id}/stop", "POST /api/tasks/{id}/retry",
		"GET /api/chief/{botId}", "GET /api/chief/{botId}/work", "POST /api/chief/{botId}/work",
		"PATCH /api/chief/{botId}/work/{id}", "DELETE /api/chief/{botId}/work/{id}",
		"GET /api/chief/{botId}/told", "POST /api/chief/told/{id}/feedback",

		// Pages are read and used, not deleted or rebuilt.
		"GET /api/pages", "GET /api/pages/{id}", "GET /api/pages/{id}/data", "GET /api/pages/{id}/data/{name}",
		"POST /api/pages/{id}/data/{name}/rows", "PATCH /api/pages/{id}/data/{name}/rows",
		"POST /api/pages/{id}/data/{name}/rows/delete", "GET /api/pages/{id}/data/{name}/changes",
		"POST /api/pages/{id}/data/{name}/undo", "POST /api/pages/{id}/actions/{key}/run",

		"GET /api/notifications", "POST /api/notifications/read", "POST /api/notifications/unread",
		"POST /api/notifications/{id}/snooze", "DELETE /api/notifications/{id}",

		"GET /api/voice", "POST /api/voice/transcribe", "POST /api/voice/speech", "GET /api/voice/terms", "POST /api/threads/{id}/voice",

		// The cards stand in the chats anyway. A device that only chats answers
		// questions of bots, and nothing else: see mayDecide.
		"GET /api/approvals", "POST /api/approvals/{id}",
	},
	domain.RightsApprove: {
		"POST /api/approvals/{id}/again", "POST /api/approvals/{id}/overrule",
	},
	domain.RightsAll: {
		"POST /api/devices/pairing-code", "PATCH /api/devices/{id}", "GET /api/device-settings", "PUT /api/device-settings",
		"PATCH /api/features",
		"POST /api/bots", "PATCH /api/bots/{id}", "DELETE /api/bots/{id}", "POST /api/bots/{id}/brain", "POST /api/bots/{id}/brain/preview",
		"POST /api/bots/{id}/duplicate", "GET /api/bot-templates", "POST /api/avatar-shapes", "GET /api/bot-limits", "PUT /api/bot-limits", "GET /api/bots/{id}/internet",
		"GET /api/bots/{id}/instructions/history", "POST /api/bots/{id}/instructions/restore",
		"POST /api/groups", "PATCH /api/groups/{id}", "DELETE /api/groups/{id}",
		"DELETE /api/tasks/{id}", "PUT /api/turn-settings",
		"GET /api/deleted", "POST /api/deleted/{kind}/{id}/restore", "DELETE /api/deleted/{kind}/{id}",
		"GET /api/agents", "POST /api/agents/{id}/install", "POST /api/agents/{id}/update", "POST /api/agents/check-updates",
		"GET /api/agent-settings", "PUT /api/agent-settings", "PUT /api/favorite-models", "POST /api/agents/{id}/login", "POST /api/agents/{id}/logout",
		"DELETE /api/agents/{id}", "GET /api/agents/{id}/models", "GET /api/login-flows/{id}", "POST /api/login-flows/{id}/input", "DELETE /api/login-flows/{id}",
		"GET /api/providers", "PUT /api/providers/{id}", "DELETE /api/providers/{id}", "GET /api/providers/{id}/models",
		"GET /api/bots/{id}/memories", "POST /api/bots/{id}/memories", "GET /api/memories/recent", "GET /api/memories/search", "GET /api/bots/{id}/memory-reach", "POST /api/bots/{id}/forget",
		"PATCH /api/memories/{id}", "DELETE /api/memories/{id}", "POST /api/memory-imports", "POST /api/memory-imports/save",
		"GET /api/routines", "GET /api/routines/week", "POST /api/routines", "PATCH /api/routines/{id}", "DELETE /api/routines/{id}", "POST /api/routines/{id}/run",
		"GET /api/routines/{id}/runs", "POST /api/routines/{id}/runs/{runId}/stop", "GET /api/routines/{id}/reports", "DELETE /api/routines/{id}/reports",
		"POST /api/items/{id}/routine-suggestion",
		"GET /api/routines/{id}/triggers/{triggerId}/key", "POST /api/routines/{id}/triggers/{triggerId}/key",
		"PUT /api/routines/{id}/triggers/{triggerId}/signing-secret", "DELETE /api/routines/{id}/triggers/{triggerId}/signing-secret",
		"POST /api/routines/{id}/triggers/{triggerId}/check",
		"GET /api/event-sources", "POST /api/event-sources/sample",
		"POST /api/event-accounts", "DELETE /api/event-accounts/{id}", "GET /api/event-accounts/{id}/options",
		"POST /api/approvals/{id}/secret",
		"GET /api/safety", "PATCH /api/safety", "GET /api/decisions", "GET /api/decisions/{id}", "POST /api/decisions/{id}/rule",
		"GET /api/approval-settings", "PATCH /api/approval-settings",
		"GET /api/approval-rules", "POST /api/approval-rules", "POST /api/approval-rules/preview", "PATCH /api/approval-rules/{id}", "DELETE /api/approval-rules/{id}",
		"GET /api/rule-suggestions", "POST /api/rule-suggestions/{id}", "PUT /api/access",
		"GET /api/secrets", "POST /api/secrets", "PATCH /api/secrets/{id}", "DELETE /api/secrets/{id}",
		"GET /api/connections", "POST /api/connections", "PATCH /api/connections/{id}", "DELETE /api/connections/{id}", "POST /api/connections/{id}/test",
		"POST /api/connections/{id}/oauth/start", "POST /api/connections/oauth/finish", "GET /api/connection-catalog",
		"GET /api/files", "GET /api/files/content", "GET /api/files/search", "POST /api/files/move", "POST /api/files/folder", "GET /api/files/zip", "POST /api/files/find", "PUT /api/files/content", "DELETE /api/files",
		"GET /api/skills", "POST /api/skills", "GET /api/skills/{name}", "PUT /api/skills/{name}", "DELETE /api/skills/{name}",
		"GET /api/skills/{name}/file", "POST /api/skills/{name}/check-update", "POST /api/skill-imports", "GET /api/skill-imports/{id}/file",
		"POST /api/skill-imports/{id}/install", "DELETE /api/skill-imports/{id}",
		"GET /api/bots/{id}/share", "POST /api/bots/{id}/share", "POST /api/bot-imports", "POST /api/bot-imports/link", "POST /api/bot-imports/text", "GET /api/bot-imports/{id}/page",
		"POST /api/bot-imports/{id}/install", "DELETE /api/bot-imports/{id}",
		"DELETE /api/pages/{id}", "GET /api/pages/{id}/versions", "GET /api/pages/{id}/versions/{version}", "POST /api/pages/{id}/restore",
		"DELETE /api/pages/{id}/data/{name}",
		"GET /api/usage", "GET /api/usage/limits", "GET /api/usage/prices", "PUT /api/usage/prices", "GET /api/usage/spending", "PATCH /api/usage/spending",
		"GET /api/link-previews/settings", "PUT /api/link-previews/settings",
		"PATCH /api/voice/settings", "GET /api/voice/voices", "GET /api/voice/server", "POST /api/voice/test", "POST /api/voice/print", "DELETE /api/voice/print", "POST /api/voice/terms", "PATCH /api/voice/terms/{term}", "DELETE /api/voice/terms/{term}",
		"GET /api/backups", "POST /api/backups", "PATCH /api/backups/settings", "POST /api/backups/cancel", "POST /api/backups/upload",
		"DELETE /api/backups/{id}", "POST /api/backups/{id}/download", "POST /api/backups/{id}/unlock", "POST /api/backups/{id}/restore", "GET /api/storage",
		"PATCH /api/backups/offsite", "POST /api/backups/offsite/test", "POST /api/backups/offsite/copy",
		"GET /api/backups/offsite/files", "POST /api/backups/offsite/files/{name}/fetch",
		"GET /api/doctor", "POST /api/doctor/{id}/fix", "GET /api/diagnostics", "GET /api/log", "PATCH /api/log",
		"GET /api/update", "POST /api/update", "PUT /api/update", "DELETE /api/update", "POST /api/update/check",
		// Whole parts with routes of their own.
		"/api/channels", "/api/channels/", "/api/ntfy", "/api/ntfy/", "/api/calendars", "/api/calendars/", "/api/apple", "/api/apple/", "/api/mail", "/api/mail/", "/api/chief/", "/api/meetings", "/api/meetings/",
	},
}

// eventRights are the events a limited device gets; all others need every
// right (TestEveryEventHasRights).
var eventRights = map[string]domain.Rights{
	events.TypeHello: domain.RightsChat, events.TypeResync: domain.RightsChat, events.TypePong: domain.RightsChat,
	events.TypeBotUpdated: domain.RightsChat, events.TypeBotDeleted: domain.RightsChat, events.TypeBotStatus: domain.RightsChat,
	events.TypeBotContext: domain.RightsChat, events.TypeBotCommands: domain.RightsChat, events.TypeSideUpdated: domain.RightsChat,
	events.TypeItemCreated: domain.RightsChat, events.TypeItemUpdated: domain.RightsChat, events.TypeItemDelta: domain.RightsChat,
	events.TypeTurnStarted: domain.RightsChat, events.TypeTurnCompleted: domain.RightsChat,
	events.TypeApprovalRequest: domain.RightsChat, events.TypeApprovalResolved: domain.RightsChat,
	events.TypeChiefUpdated: domain.RightsChat,
	events.TypeNotification: domain.RightsChat, events.TypeNotificationUpdated: domain.RightsChat, events.TypeNotificationDeleted: domain.RightsChat,
	events.TypePageUpdated: domain.RightsChat, events.TypePageDeleted: domain.RightsChat, events.TypePageData: domain.RightsChat, events.TypePageAction: domain.RightsChat,
	events.TypeGroupUpdated: domain.RightsChat, events.TypeGroupDeleted: domain.RightsChat, events.TypeGroupStatus: domain.RightsChat,
	events.TypeTaskUpdated: domain.RightsChat, events.TypeTaskDeleted: domain.RightsChat,
	events.TypeChatList: domain.RightsChat, events.TypeFeatures: domain.RightsChat,

	events.TypeSkillsChanged: domain.RightsAll, events.TypeRoutineUpdated: domain.RightsAll, events.TypeRoutineDeleted: domain.RightsAll, events.TypeRoutineRun: domain.RightsAll,
	events.TypeAgentUpdated: domain.RightsAll, events.TypeFavoriteModels: domain.RightsAll, events.TypeLoginUpdated: domain.RightsAll, events.TypeConnection: domain.RightsAll,
	events.TypeUsageLimits: domain.RightsAll, events.TypeComputerRequest: domain.RightsAll, events.TypeComputerCancel: domain.RightsAll,
	events.TypeMeetingUpdated: domain.RightsAll, events.TypeMeetingSegments: domain.RightsAll, events.TypeMeetingDeleted: domain.RightsAll,
	events.TypeMeetingsSetup: domain.RightsAll, events.TypeMeetingsUpcoming: domain.RightsAll,
	events.TypeDeletedChanged: domain.RightsAll, events.TypeBackups: domain.RightsAll, events.TypeServerDisk: domain.RightsAll,
}

// rightsMux finds the entry of a request the way the server finds its route.
var rightsMux = func() *http.ServeMux {
	m := http.NewServeMux()
	for _, patterns := range routeRights {
		for _, p := range patterns {
			m.Handle(p, http.NotFoundHandler())
		}
	}
	return m
}()

var rightsOf = func() map[string]domain.Rights {
	m := map[string]domain.Rights{}
	for rights, patterns := range routeRights {
		for _, p := range patterns {
			m[p] = rights
		}
	}
	return m
}()

// needs is the right a request asks for.
func needs(r *http.Request) domain.Rights {
	_, pattern := rightsMux.Handler(r)
	if n := rightsOf[pattern]; n != "" {
		return n
	}
	return domain.RightsAll
}

// mayAll reports whether the device behind a request has every right.
func mayAll(r *http.Request) bool { return may(r, domain.RightsAll) }

func may(r *http.Request, need domain.Rights) bool {
	rights, _ := r.Context().Value(rightsKey).(domain.Rights)
	return rights.Cover(need)
}

func limitedErr(need domain.Rights) error {
	what := "This device may only chat."
	if need == domain.RightsAll {
		what = "This device may not do that."
	}
	return httpx.Err(403, "device_limited", what, "Change its rights on a device that may do everything, in Settings › Devices.")
}

// withoutSetup leaves the names and models a chat shows, without the addresses,
// keys and faults of how they are set up.
func withoutSetup(b *domain.BrainsResponse) {
	for i := range b.Agents {
		b.Agents[i].AuthMethods, b.Agents[i].LastError, b.Agents[i].UpdateError = []domain.AuthMethod{}, nil, nil
	}
	for i := range b.Providers {
		b.Providers[i].BaseURL, b.Providers[i].KeyHint, b.Providers[i].LastError = nil, nil, nil
	}
}

// mayDecide: a device that only chats answers the questions of bots. One that
// approves says yes or no to one request; a rule would count for all later ones.
func (s *Server) mayDecide(r *http.Request, decision string) error {
	if mayAll(r) {
		return nil
	}
	ar, err := s.Store.ApprovalRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "approval")
	}
	switch {
	case ar.Kind == approvals.KindQuestion:
		return nil
	case !may(r, domain.RightsApprove):
		return limitedErr(domain.RightsApprove)
	case decision == domain.DecisionAllowAlways || decision == domain.DecisionDenyAlways:
		return httpx.Err(403, "device_limited", "This device may not make rules.", "Allow or deny it once here, or make the rule on a device that may do everything.")
	case decision == domain.DecisionDeny:
		return nil
	case ar.Kind == approvals.KindSite:
		return httpx.Err(403, "device_limited", "This device may not add a website for good.", "Deny it here, or allow it on a device that may do everything.")
	case approvals.Lasts(ar):
		return httpx.Err(403, "device_limited", "This device may not allow something that lasts.", "Deny it here, or allow it on a device that may do everything.")
	}
	return nil
}

// ws streams what the device may see. What it sends (computer use, Apple
// data) counts only from a device with every right.
func (s *Server) ws(w http.ResponseWriter, r *http.Request) error {
	id := deviceID(r)
	rights, _ := r.Context().Value(rightsKey).(domain.Rights)
	limits := &events.Limits{Rights: rights, StillValid: func() bool {
		d, err := s.Store.Device(context.Background(), id)
		return err == nil && d.Rights == rights
	}}
	if rights != domain.RightsAll {
		limits.ListensOnlyTo = func(typ string) bool { return rights.Cover(eventRights[typ]) }
	}
	r, done := s.untilStop(r)
	defer done()
	s.Hub.ServeLimited(w, r, id, limits)
	s.touch(id) // an open connection is use, too
	return nil
}

// patchDevice changes the rights of a device.
func (s *Server) patchDevice(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Rights domain.Rights `json:"rights"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !in.Rights.Valid() {
		return invalidErr("rights must be all, approve or chat")
	}
	d, err := s.Store.SetDeviceRights(r.Context(), r.PathValue("id"), in.Rights)
	if errors.Is(err, store.ErrLastDevice) {
		return httpx.Err(409, "last_device", "At least one device must be able to do everything.", "Give another device every right first.")
	}
	if err != nil {
		return toNotFound(err, "device")
	}
	s.Hub.Disconnect(d.ID) // it comes back with its new rights
	httpx.Write(w, 200, d)
	return nil
}

// --- devices nobody uses ---

const settingSignOutDays = "devices_sign_out_days"

func (s *Server) deviceSettings(ctx context.Context) (out domain.DeviceSettings, err error) {
	v, err := s.Store.Setting(ctx, settingSignOutDays)
	if err != nil || v == "" {
		return out, err
	}
	out.SignOutAfterDays, err = strconv.Atoi(v)
	return out, err
}

func (s *Server) getDeviceSettings(w http.ResponseWriter, r *http.Request) error {
	out, err := s.deviceSettings(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

func (s *Server) putDeviceSettings(w http.ResponseWriter, r *http.Request) error {
	var in domain.DeviceSettings
	if err := decode(r, &in); err != nil {
		return err
	}
	if !slices.Contains([]int{0, 30, 90}, in.SignOutAfterDays) {
		return invalidErr("signOutAfterDays must be 0, 30 or 90")
	}
	if err := s.Store.SetSetting(r.Context(), settingSignOutDays, strconv.Itoa(in.SignOutAfterDays)); err != nil {
		return err
	}
	if err := s.signOutIdle(r.Context()); err != nil {
		return err
	}
	return s.getDeviceSettings(w, r)
}

// signOutIdle deletes devices that were not used for the time in the
// settings. It runs when devices are listed and when one of them comes back,
// so an old device never gets in, also without a timer.
func (s *Server) signOutIdle(ctx context.Context) error {
	set, err := s.deviceSettings(ctx)
	if err != nil || set.SignOutAfterDays == 0 {
		return err
	}
	gone, err := s.Store.DeleteIdleDevices(ctx, idleSince(set.SignOutAfterDays), s.Hub.OnlineDevices())
	for _, id := range gone {
		s.Log.Info("api: signed out a device that was not used", "device", id, "days", set.SignOutAfterDays)
	}
	return err
}

func idleSince(days int) time.Time { return domain.Now().Add(-time.Duration(days) * 24 * time.Hour) }

// knownDevice finds the device of a token. One that was not used for too long
// is signed out at this moment.
func (s *Server) knownDevice(ctx context.Context, token string) (domain.Device, error) {
	d, err := s.Store.DeviceByTokenHash(ctx, auth.HashToken(token))
	if err != nil {
		return d, err
	}
	set, err := s.deviceSettings(ctx)
	if err != nil {
		return d, err
	}
	if days := set.SignOutAfterDays; days > 0 && d.LastSeenAt.Before(idleSince(days)) {
		if err := s.signOutIdle(ctx); err != nil {
			return d, err
		}
		return s.Store.DeviceByTokenHash(ctx, auth.HashToken(token)) // it may be the last one
	}
	return d, nil
}
