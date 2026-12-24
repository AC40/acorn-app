package channels

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
)

// Input creates or (partly) changes a channel. Secret values are
// write-only: they go into the vault and are never shown again.
type Input struct {
	Kind     string         `json:"kind"`
	Name     *string        `json:"name,omitempty"`
	BotID    *string        `json:"botId,omitempty"`
	Enabled  *bool          `json:"enabled,omitempty"`
	Telegram *TelegramInput `json:"telegram,omitempty"`
	Email    *EmailInput    `json:"email,omitempty"`
}

// TelegramInput sets up a Telegram channel. Give token (pasted) or
// tokenSecret (the name of a vault secret).
type TelegramInput struct {
	Token             *string `json:"token,omitempty"`
	TokenSecret       *string `json:"tokenSecret,omitempty"`
	MirrorAll         *bool   `json:"mirrorAll,omitempty"`
	SendApprovals     *bool   `json:"sendApprovals,omitempty"`
	SendNotifications *bool   `json:"sendNotifications,omitempty"`
	NotifyAllBots     *bool   `json:"notifyAllBots,omitempty"`
}

// EmailInput sets up an email channel (Zoho Mail API).
type EmailInput struct {
	Provider       *string   `json:"provider,omitempty"`
	DataCenter     *string   `json:"dataCenter,omitempty"`
	AccountAddress *string   `json:"accountAddress,omitempty"`
	BotAddresses   *[]string `json:"botAddresses,omitempty"`
	MatchAll       *bool     `json:"matchAll,omitempty"`
	WatchFolder    *string   `json:"watchFolder,omitempty"`
	Folder         *string   `json:"folder,omitempty"`
	Move           *bool     `json:"move,omitempty"`
	PollSeconds    *int      `json:"pollSeconds,omitempty"`
	AllowedSenders *[]string `json:"allowedSenders,omitempty"`
	ClientID       *string   `json:"clientId,omitempty"`
	// The client secret: pasted, or the name of a vault secret.
	ClientSecret       *string `json:"clientSecret,omitempty"`
	ClientSecretSecret *string `json:"clientSecretSecret,omitempty"`
	// The sign-in: a one-time Self Client code that Acorn trades for a
	// refresh token, a pasted refresh token, or a vault secret holding one.
	GrantCode          *string `json:"grantCode,omitempty"`
	RefreshToken       *string `json:"refreshToken,omitempty"`
	RefreshTokenSecret *string `json:"refreshTokenSecret,omitempty"`
	// Advanced: other hosts than the data center's (tests, proxies).
	AccountsURL *string `json:"accountsUrl,omitempty"`
	APIURL      *string `json:"apiUrl,omitempty"`
}

// apiError is an error in the protocol's error shape.
type apiError struct {
	Status        int
	Code, Message string
	Hint          string
}

func (e *apiError) Error() string { return e.Message }

func invalid(msg, hint string) error {
	return &apiError{Status: 400, Code: "invalid_input", Message: msg, Hint: hint}
}

func notFound() error {
	return &apiError{Status: 404, Code: "not_found", Message: "This channel does not exist.", Hint: "Reload the list of channels."}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var ae *apiError
	if !errors.As(err, &ae) {
		ae = &apiError{Status: 500, Code: "internal", Message: err.Error(), Hint: "Try again. If it keeps failing, check the server log."}
	}
	writeJSON(w, ae.Status, map[string]any{"error": map[string]string{"code": ae.Code, "message": ae.Message, "hint": ae.Hint}})
}

// Handler serves /api/channels (mount it with device auth).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	h := func(fn func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if err := fn(w, r); err != nil {
				writeErr(w, err)
			}
		}
	}
	mux.HandleFunc("GET /api/channels", h(func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, 200, s.List())
		return nil
	}))
	mux.HandleFunc("POST /api/channels", h(func(w http.ResponseWriter, r *http.Request) error {
		var in Input
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.Create(r.Context(), in)
		if err != nil {
			return err
		}
		writeJSON(w, 201, c)
		return nil
	}))
	mux.HandleFunc("GET /api/channels/{id}", h(func(w http.ResponseWriter, r *http.Request) error {
		c, ok := s.View(r.PathValue("id"))
		if !ok {
			return notFound()
		}
		writeJSON(w, 200, c)
		return nil
	}))
	mux.HandleFunc("PATCH /api/channels/{id}", h(func(w http.ResponseWriter, r *http.Request) error {
		var in Input
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.Patch(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	}))
	mux.HandleFunc("DELETE /api/channels/{id}", h(func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Delete(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}))
	mux.HandleFunc("POST /api/channels/{id}/link", h(func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.NewLink(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	}))
	mux.HandleFunc("DELETE /api/channels/{id}/chats/{chatId}", h(func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.Unlink(r.Context(), r.PathValue("id"), r.PathValue("chatId"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	}))
	mux.HandleFunc("POST /api/channels/{id}/test", h(func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.Test(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	}))
	mux.HandleFunc("POST /api/channels/{id}/signin", h(func(w http.ResponseWriter, r *http.Request) error {
		var in EmailInput
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.Patch(r.Context(), r.PathValue("id"), Input{Email: &in})
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	}))
	return mux
}

func decode(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return invalid("The request could not be read.", "")
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return invalid("The request is not valid JSON: "+err.Error(), "")
	}
	return nil
}

// TestResult is the answer of POST /api/channels/{id}/test.
type TestResult struct {
	OK      bool    `json:"ok"`
	Message string  `json:"message"`
	Channel Channel `json:"channel"`
}

// Create adds a channel. It checks the credentials before saving.
func (s *Service) Create(ctx context.Context, in Input) (Channel, error) {
	now := domain.Now()
	r := record{ID: domain.NewID(), Kind: in.Kind, Enabled: true, CreatedAt: now, UpdatedAt: now}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.BotID == nil || strings.TrimSpace(*in.BotID) == "" {
		return Channel{}, invalid("Choose the bot this channel delivers to.", "")
	}
	b, err := s.Store.Bot(ctx, *in.BotID)
	if err != nil {
		return Channel{}, invalid("There is no bot "+*in.BotID+".", "")
	}
	r.BotID = b.ID
	switch in.Kind {
	case KindTelegram:
		r.Telegram = &tgConfig{SendNotifications: true}
		if in.Telegram == nil || (in.Telegram.Token == nil && in.Telegram.TokenSecret == nil) {
			return Channel{}, invalid("Paste the bot token from @BotFather.", "")
		}
		if err := s.applyTelegram(ctx, &r, in.Telegram); err != nil {
			s.dropOwned(ctx, r)
			return Channel{}, err
		}
		r.Telegram.LinkCode, r.Telegram.LinkExpires = randomCode(12), s.Now().Add(linkTTL)
		r.Name = "Telegram"
		if r.Telegram.BotUsername != "" {
			r.Name = "@" + r.Telegram.BotUsername
		}
	case KindEmail:
		r.Email = &emailConfig{Move: true}
		if in.Email == nil {
			return Channel{}, invalid("Fill in the email settings.", "")
		}
		if err := s.applyEmail(ctx, &r, in.Email); err != nil {
			s.dropOwned(ctx, r)
			return Channel{}, err
		}
		r.Name = r.Email.AccountAddress
		if len(r.Email.BotAddresses) > 0 {
			r.Name = r.Email.BotAddresses[0]
		}
	default:
		return Channel{}, invalid("Unknown kind of channel. Use telegram or email.", "")
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		r.Name = strings.TrimSpace(*in.Name)
	}
	if err := s.save(ctx, r); err != nil {
		s.dropOwned(ctx, r)
		return Channel{}, err
	}
	s.restart(r.ID)
	c, _ := s.View(r.ID)
	return c, nil
}

// Patch changes a channel.
func (s *Service) Patch(ctx context.Context, id string, in Input) (Channel, error) {
	r, ok := s.get(id)
	if !ok {
		return Channel{}, notFound()
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		r.Name = strings.TrimSpace(*in.Name)
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.BotID != nil {
		b, err := s.Store.Bot(ctx, *in.BotID)
		if err != nil {
			return Channel{}, invalid("There is no bot "+*in.BotID+".", "")
		}
		r.BotID = b.ID
	}
	if in.Telegram != nil {
		if r.Telegram == nil {
			return Channel{}, invalid("This is not a Telegram channel.", "")
		}
		if err := s.applyTelegram(ctx, &r, in.Telegram); err != nil {
			return Channel{}, err
		}
	}
	if in.Email != nil {
		if r.Email == nil {
			return Channel{}, invalid("This is not an email channel.", "")
		}
		if err := s.applyEmail(ctx, &r, in.Email); err != nil {
			return Channel{}, err
		}
	}
	r.UpdatedAt = domain.Now()
	// Changes that the runner reads at start (token, account, folders)
	// take effect with a restart; the runner state is kept.
	if err := s.save(ctx, r); err != nil {
		return Channel{}, err
	}
	s.restart(id)
	c, _ := s.View(id)
	return c, nil
}

// Delete removes a channel and the secrets it made.
func (s *Service) Delete(ctx context.Context, id string) error {
	r, ok := s.get(id)
	if !ok {
		return notFound()
	}
	s.stop(id)
	if err := s.Store.DeleteSetting(ctx, settingPrefix+id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.recs, id)
	delete(s.status, id)
	s.mu.Unlock()
	s.dropOwned(ctx, r)
	s.Bus.Publish(TypeChannelDeleted, map[string]string{"id": id})
	return nil
}

func (s *Service) dropOwned(ctx context.Context, r record) {
	for _, name := range r.OwnedSecrets {
		if x, err := s.Store.Secret(ctx, name); err == nil {
			_ = s.Store.DeleteSecret(ctx, x.ID)
		}
	}
}

// NewLink makes a new one-time link code for a Telegram channel.
func (s *Service) NewLink(ctx context.Context, id string) (Channel, error) {
	r, ok := s.get(id)
	if !ok {
		return Channel{}, notFound()
	}
	if r.Telegram == nil {
		return Channel{}, invalid("Only Telegram channels are linked.", "")
	}
	code, exp := randomCode(12), s.Now().Add(linkTTL)
	if _, err := s.update(ctx, id, true, func(r *record) bool {
		r.Telegram.LinkCode, r.Telegram.LinkExpires = code, exp
		return true
	}); err != nil {
		return Channel{}, err
	}
	c, _ := s.View(id)
	return c, nil
}

// Unlink removes a linked Telegram chat.
func (s *Service) Unlink(ctx context.Context, id, chatID string) (Channel, error) {
	chat, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return Channel{}, invalid("Unknown chat.", "")
	}
	r, ok := s.get(id)
	if !ok || r.Telegram == nil {
		return Channel{}, notFound()
	}
	if _, err := s.update(ctx, id, true, func(r *record) bool {
		var keep []linkedChat
		for _, c := range r.Telegram.Chats {
			if c.ID != chat {
				keep = append(keep, c)
			}
		}
		r.Telegram.Chats = keep
		return true
	}); err != nil {
		return Channel{}, err
	}
	s.restart(id)
	c, _ := s.View(id)
	return c, nil
}

// Test sends a test message (Telegram) or checks the mailbox now (email).
func (s *Service) Test(ctx context.Context, id string) (TestResult, error) {
	r, ok := s.get(id)
	if !ok {
		return TestResult{}, notFound()
	}
	res := TestResult{OK: true}
	switch r.Kind {
	case KindTelegram:
		c, err := s.tgClientFor(ctx, r)
		if err != nil {
			res.OK, res.Message = false, err.Error()
			break
		}
		if len(r.Telegram.Chats) == 0 {
			res.OK, res.Message = false, "No chat is linked yet. Open the link in Telegram first."
			break
		}
		sent := 0
		for _, ch := range r.Telegram.chatIDs() {
			if _, err := c.sendMessage(ctx, ch, "Test from Acorn: this chat reaches "+s.botName(ctx, r.BotID)+".", false, nil, 0); err != nil {
				res.OK, res.Message = false, tgHuman(err)
				continue
			}
			sent++
		}
		if res.OK {
			res.Message = "Sent a test message to Telegram."
		}
	case KindEmail:
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if err := s.checkEmail(cctx, id); err != nil {
			res.OK, res.Message = false, err.Error()
			if errors.Is(err, errZohoSignIn) {
				res.Message = "Sign in again: Zoho no longer accepts the stored sign-in."
			}
			break
		}
		r, _ = s.get(id)
		res.Message = "The mailbox was checked."
		if n := r.Email.MovedAtStart; n != nil && *n > 0 {
			if *n == 1 {
				res.Message += " 1 mail that was already there was moved to " + r.Email.Folder + " without delivery."
			} else {
				res.Message += " " + plural(*n, "mail") + " that were already there were moved to " + r.Email.Folder + " without delivery."
			}
		}
	}
	c, _ := s.View(id)
	res.Channel = c
	return res, nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func (s *Service) applyTelegram(ctx context.Context, r *record, in *TelegramInput) error {
	t := r.Telegram
	switch {
	case in.Token != nil && strings.TrimSpace(*in.Token) != "":
		token := strings.TrimSpace(*in.Token)
		c := &tgClient{http: s.HTTP, base: s.TelegramURL, token: token}
		me, err := c.getMe(ctx)
		if err != nil {
			return invalid(tgHuman(err), "Copy the token again from @BotFather (/mybots › API Token).")
		}
		name, err := s.replaceSecret(ctx, r, t.TokenSecret, "TELEGRAM_BOT_TOKEN", "Telegram bot @"+me.Username, token)
		if err != nil {
			return err
		}
		t.TokenSecret, t.BotUsername, t.BotUserID, t.BotName = name, me.Username, me.ID, me.FirstName
		t.Offset = 0
	case in.TokenSecret != nil && strings.TrimSpace(*in.TokenSecret) != "":
		name, err := s.checkSecretRef(ctx, *in.TokenSecret)
		if err != nil {
			return err
		}
		token, _ := s.secretValue(ctx, name)
		c := &tgClient{http: s.HTTP, base: s.TelegramURL, token: strings.TrimSpace(token)}
		me, err := c.getMe(ctx)
		if err != nil {
			return invalid(tgHuman(err), "Check the value of the secret "+name+".")
		}
		if name != t.TokenSecret {
			t.Offset = 0
		}
		t.TokenSecret, t.BotUsername, t.BotUserID, t.BotName = name, me.Username, me.ID, me.FirstName
	}
	setBool := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	setBool(&t.MirrorAll, in.MirrorAll)
	setBool(&t.SendApprovals, in.SendApprovals)
	setBool(&t.SendNotifications, in.SendNotifications)
	setBool(&t.NotifyAllBots, in.NotifyAllBots)
	return nil
}

func cleanList(in []string) []string {
	var out []string
	for _, v := range in {
		for _, p := range strings.Split(v, ",") {
			p = strings.ToLower(strings.TrimSpace(p))
			if p != "" && !contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *Service) applyEmail(ctx context.Context, r *record, in *EmailInput) error {
	e := r.Email
	old := *e
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&e.Provider, in.Provider)
	set(&e.DataCenter, in.DataCenter)
	set(&e.AccountAddress, in.AccountAddress)
	set(&e.WatchFolder, in.WatchFolder)
	set(&e.Folder, in.Folder)
	set(&e.ClientID, in.ClientID)
	set(&e.AccountsURL, in.AccountsURL)
	set(&e.APIURL, in.APIURL)
	e.AccountAddress = strings.ToLower(e.AccountAddress)
	e.DataCenter = strings.ToLower(e.DataCenter)
	if in.BotAddresses != nil {
		e.BotAddresses = cleanList(*in.BotAddresses)
	}
	if in.AllowedSenders != nil {
		e.AllowedSenders = cleanList(*in.AllowedSenders)
	}
	if in.MatchAll != nil {
		e.MatchAll = *in.MatchAll
	}
	if in.Move != nil {
		e.Move = *in.Move
	}
	if in.PollSeconds != nil {
		e.PollSeconds = *in.PollSeconds
	}
	e.defaults()
	if e.Provider != ProviderZoho {
		return invalid("Only Zoho Mail is supported for now.", "")
	}
	if _, _, err := e.hosts(); err != nil {
		return invalid("Unknown Zoho data center "+e.DataCenter+".", "Use one of com, eu, in, com.au, jp, ca, uk, sa.")
	}
	if len(e.BotAddresses) == 0 && !e.MatchAll {
		return invalid("Enter the bot's address (the address mail for the bot is sent to).", "Or turn on \"Every mail in this mailbox\".")
	}
	if e.ClientID == "" {
		return invalid("Enter the client id of your Zoho Self Client.", "Zoho API Console › Self Client › Client Secret.")
	}
	if strings.EqualFold(strings.Trim(e.Folder, "/"), strings.Trim(e.WatchFolder, "/")) && e.Move {
		return invalid("The bot's folder must differ from the watched folder.", "")
	}
	switch {
	case in.ClientSecret != nil && strings.TrimSpace(*in.ClientSecret) != "":
		name, err := s.replaceSecret(ctx, r, e.ClientSecretSecret, "ZOHO_CLIENT_SECRET", "Zoho Self Client secret", strings.TrimSpace(*in.ClientSecret))
		if err != nil {
			return err
		}
		e.ClientSecretSecret = name
	case in.ClientSecretSecret != nil && strings.TrimSpace(*in.ClientSecretSecret) != "":
		name, err := s.checkSecretRef(ctx, *in.ClientSecretSecret)
		if err != nil {
			return err
		}
		e.ClientSecretSecret = name
	}
	if e.ClientSecretSecret == "" {
		return invalid("Enter the client secret of your Zoho Self Client.", "")
	}
	accountsURL, apiURL, _ := e.hosts()
	signIn := false
	switch {
	case in.GrantCode != nil && strings.TrimSpace(*in.GrantCode) != "":
		secret, err := s.secretValue(ctx, e.ClientSecretSecret)
		if err != nil {
			return invalid(err.Error(), "")
		}
		refresh, err := exchangeGrantCode(ctx, s.HTTP, accountsURL, e.ClientID, strings.TrimSpace(secret), *in.GrantCode)
		if err != nil {
			return invalid(err.Error()+".", "Scopes for the code: "+ZohoScopes)
		}
		name, err := s.replaceSecret(ctx, r, e.RefreshTokenSecret, "ZOHO_REFRESH_TOKEN", "Zoho Mail sign-in", refresh)
		if err != nil {
			return err
		}
		e.RefreshTokenSecret, signIn = name, true
	case in.RefreshToken != nil && strings.TrimSpace(*in.RefreshToken) != "":
		name, err := s.replaceSecret(ctx, r, e.RefreshTokenSecret, "ZOHO_REFRESH_TOKEN", "Zoho Mail sign-in", strings.TrimSpace(*in.RefreshToken))
		if err != nil {
			return err
		}
		e.RefreshTokenSecret, signIn = name, true
	case in.RefreshTokenSecret != nil && strings.TrimSpace(*in.RefreshTokenSecret) != "":
		name, err := s.checkSecretRef(ctx, *in.RefreshTokenSecret)
		if err != nil {
			return err
		}
		e.RefreshTokenSecret, signIn = name, true
	}
	if e.RefreshTokenSecret == "" {
		return invalid("Paste a code from your Zoho Self Client (Generate Code) so Acorn can sign in.", "Scopes: "+ZohoScopes)
	}
	// Anything about the account or folders found earlier is looked up
	// again; the poll state stays unless the mailbox changed.
	mailboxChanged := old.AccountAddress != e.AccountAddress || old.DataCenter != e.DataCenter || old.APIURL != e.APIURL ||
		!strings.EqualFold(old.WatchFolder, e.WatchFolder)
	e.AccountID, e.WatchFolderID, e.FolderID, e.FromAddress = "", "", "", ""
	if mailboxChanged {
		e.Primed, e.Watermark, e.Seen, e.MovedAtStart = false, 0, nil, nil
	}
	// Check the sign-in and the account before saving.
	if signIn || mailboxChanged || old.ClientID != e.ClientID || old.ClientSecretSecret != e.ClientSecretSecret {
		secret, err := s.secretValue(ctx, e.ClientSecretSecret)
		if err != nil {
			return invalid(err.Error(), "")
		}
		refresh, err := s.secretValue(ctx, e.RefreshTokenSecret)
		if err != nil {
			return invalid(err.Error(), "")
		}
		c := &zohoClient{http: s.HTTP, accountsURL: accountsURL, apiURL: apiURL, clientID: e.ClientID,
			clientSecret: strings.TrimSpace(secret), refreshToken: strings.TrimSpace(refresh)}
		accs, err := c.accounts(ctx)
		if err != nil {
			if errors.Is(err, errZohoSignIn) {
				return invalid("Zoho does not accept this sign-in.", "Make a new code in the Zoho API Console (Self Client › Generate Code) with the scopes "+ZohoScopes+", and check the data center.")
			}
			return invalid("Zoho Mail did not answer as expected: "+err.Error(), "Check the data center and the scopes: "+ZohoScopes)
		}
		found := e.AccountAddress == ""
		for _, a := range accs {
			if contains(a.addresses(), e.AccountAddress) {
				found = true
			}
		}
		if !found || len(accs) == 0 {
			return invalid("This Zoho sign-in has no mail account "+e.AccountAddress+".", "Sign in with the Zoho user that owns the mailbox.")
		}
	}
	return nil
}
