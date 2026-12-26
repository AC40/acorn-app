package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

// SlackInfo is the Slack part of a channel's public view.
type SlackInfo struct {
	Team           string          `json:"team"`
	BotName        string          `json:"botName"`
	BotTokenSecret string          `json:"botTokenSecret"`
	AppTokenSecret string          `json:"appTokenSecret"`
	User           *LinkedChatInfo `json:"user"`
	// OpenURL opens the direct message with the app.
	OpenURL *string `json:"openUrl"`
	LinkInfo
	ChatSwitches
}

// SlackInput sets up a Slack channel. Each token is pasted, or the name of a
// vault secret that holds it.
type SlackInput struct {
	BotToken       *string `json:"botToken,omitempty"`
	BotTokenSecret *string `json:"botTokenSecret,omitempty"`
	AppToken       *string `json:"appToken,omitempty"`
	AppTokenSecret *string `json:"appTokenSecret,omitempty"`
	ChatSwitchesInput
}

func (t *slackConfig) show(c *Channel) {
	in := &SlackInfo{Team: t.Team, BotName: t.BotName, BotTokenSecret: t.BotTokenSecret, AppTokenSecret: t.AppTokenSecret,
		LinkInfo: t.linkCode.info(), ChatSwitches: t.ChatSwitches}
	if t.User != nil {
		in.User = &LinkedChatInfo{ID: t.User.ID, Name: t.Team, LinkedAt: t.User.LinkedAt}
	}
	if t.AppID != "" {
		in.OpenURL = domain.Ptr("https://slack.com/app_redirect?" + url.Values{"app": {t.AppID}, "team": {t.TeamID}}.Encode())
	}
	c.Slack = in
}

func (t *slackConfig) title() string { return cmp.Or(t.Team, "Slack") }

// check tries new tokens with Slack.
func (t *slackConfig) check(ctx context.Context, s *Service, id string, all Input) (setup, error) {
	in := all.Slack
	if in == nil {
		return setup{}, nil
	}
	bot := &credential{current: t.BotTokenSecret, base: "SLACK_BOT_TOKEN"}
	if err := s.pick(ctx, bot, in.BotToken, in.BotTokenSecret); err != nil {
		return setup{}, err
	}
	app := &credential{current: t.AppTokenSecret, base: "SLACK_APP_TOKEN"}
	if err := s.pick(ctx, app, in.AppToken, in.AppTokenSecret); err != nil {
		return setup{}, err
	}
	// The two are easy to mix up.
	if bot.value != "" && !strings.HasPrefix(bot.value, "xoxb-") {
		return setup{}, httpx.Invalid("The Bot User OAuth Token starts with xoxb-.", "Your app at api.slack.com/apps › OAuth & Permissions.")
	}
	if app.value != "" && !strings.HasPrefix(app.value, "xapp-") {
		return setup{}, httpx.Invalid("The app-level token starts with xapp-.", "Your app at api.slack.com/apps › Basic Information › App-Level Tokens.")
	}
	if bot.name == "" && bot.value == "" || app.name == "" && app.value == "" {
		return setup{}, httpx.Invalid("Paste both tokens of your Slack app.", "The bot token starts with xoxb-, the app-level token with xapp-.")
	}
	c := s.slackClient(bot.value, app.value)
	me := slackAuth{Team: t.Team}
	if bot.value != "" {
		var err error
		if me, err = c.authTest(ctx); err != nil {
			return setup{}, httpx.Invalid(slackHuman(err, "bot token"), "OAuth & Permissions › Bot User OAuth Token.")
		}
		// Slack gives each message to one of the connections of an app.
		for _, r := range s.all() {
			if r.Slack != nil && r.ID != id && r.Slack.TeamID == me.TeamID && r.Slack.BotUserID == me.UserID {
				return setup{}, httpx.Invalid("The channel "+r.Name+" already uses this Slack app.", "Make an app of its own for each bot.")
			}
		}
	}
	if app.value != "" {
		if _, err := c.openSocket(ctx); err != nil {
			return setup{}, httpx.Invalid(slackHuman(err, "app-level token"), "It needs the scope connections:write, and Socket Mode must be on.")
		}
	}
	bot.label, app.label = "Slack bot in "+me.Team, "Slack connection in "+me.Team
	return setup{creds: []*credential{bot, app}, apply: func(r *record) {
		t := r.Slack
		in.apply(&t.ChatSwitches)
		t.BotTokenSecret, t.AppTokenSecret = bot.name, app.name
		if bot.value == "" {
			return
		}
		t.identify(me)
	}}, nil
}

// SlackManifest is what makes the Slack app: the text to paste, and a link
// that opens Slack with it filled in.
type SlackManifest struct {
	Manifest  string `json:"manifest"`
	CreateURL string `json:"createUrl"`
}

// slackManifest describes an app for a bot (docs.slack.dev/reference/app-manifest).
// It can read and answer its own direct messages and nothing else.
func slackManifest(bot string) SlackManifest {
	m := map[string]any{
		"display_information": map[string]any{"name": domain.Truncate(bot, 34), "description": "Talk to " + domain.Truncate(bot, 80) + " in Acorn."},
		"features": map[string]any{
			"app_home": map[string]any{"home_tab_enabled": false, "messages_tab_enabled": true, "messages_tab_read_only_enabled": false},
			"bot_user": map[string]any{"display_name": domain.Truncate(bot, 79), "always_online": true},
		},
		"oauth_config": map[string]any{"scopes": map[string]any{"bot": []string{"chat:write", "files:read", "files:write", "im:history", "reactions:write"}}},
		"settings": map[string]any{
			"event_subscriptions":    map[string]any{"bot_events": []string{"message.im"}},
			"interactivity":          map[string]any{"is_enabled": true},
			"org_deploy_enabled":     false,
			"socket_mode_enabled":    true,
			"token_rotation_enabled": false,
		},
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return SlackManifest{Manifest: string(b), CreateURL: "https://api.slack.com/apps?" + url.Values{"new_app": {"1"}, "manifest_json": {string(b)}}.Encode()}
}
