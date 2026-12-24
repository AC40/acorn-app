package api

import (
	"errors"
	"net/http"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// decidedBy names the device that answers.
func (s *Server) decidedBy(r *http.Request) string {
	if d, err := s.Store.Device(r.Context(), deviceID(r)); err == nil {
		return d.Name
	}
	return "device"
}

func (s *Server) decideApproval(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Decision    string                  `json:"decision"`
		Note        string                  `json:"note"`
		Scope       *domain.RuleScope       `json:"scope"`
		Email       *approvals.EmailEdit    `json:"email"`
		Answers     []domain.QuestionAnswer `json:"answers"`
		Attachments []domain.AttachmentRef  `json:"attachments"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.checkUploads(r, in.Attachments); err != nil {
		return err
	}
	ar, err := s.Approvals.DecideWith(r.Context(), r.PathValue("id"), approvals.Answer{Decision: in.Decision, Note: in.Note,
		Scope: in.Scope, Email: in.Email, Answers: in.Answers, Attachments: in.Attachments}, s.decidedBy(r))
	if err != nil {
		return toNotFound(err, "approval")
	}
	writeJSON(w, 200, ar)
	return nil
}

// checkUploads makes sure that attachments are real uploads and fills in
// what the client left out.
func (s *Server) checkUploads(r *http.Request, atts []domain.AttachmentRef) error {
	for i, a := range atts {
		up, err := s.Store.Upload(r.Context(), a.ID)
		if err != nil {
			return invalidErr("attachment " + a.ID + " was not uploaded")
		}
		atts[i] = up.AttachmentRef
	}
	return nil
}

// saveRequestedSecret answers a secret_request: the value goes straight into
// the vault. It is never part of the request, its card, an event or a log.
func (s *Server) saveRequestedSecret(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Value string `json:"value"`
		// AllBots lets every bot use a new secret; else only the one that asked.
		AllBots bool `json:"allBots"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	// A copied value often ends with a line break, which no field shows.
	value := strings.Trim(in.Value, "\r\n")
	if strings.TrimSpace(value) == "" {
		return invalidErr("the secret needs a value")
	}
	ctx := r.Context()
	ar, err := s.Approvals.SaveSecret(ctx, r.PathValue("id"), s.decidedBy(r), func(ar domain.ApprovalRequest) error {
		ask := ar.SecretRequest
		bot, err := s.Store.Bot(ctx, ar.BotID)
		if err != nil {
			return toNotFound(err, "bot")
		}
		now := domain.Now()
		old, err := s.Store.Secret(ctx, ask.Name)
		switch {
		case err == nil && (!ask.Replaces || !domain.SecretAllowed(old, bot)):
			// It was made or closed to this bot after the bot asked. The card
			// did not say that a value gets replaced, so it is not.
			return errf(409, "conflict", "A secret named "+ask.Name+" already exists.",
				"Change it, or let "+bot.Name+" use it, in Settings › Secrets. Then answer this card with “Not now”.")
		case err == nil:
			old.UpdatedAt = now
			return s.Store.UpdateSecret(ctx, old, &value)
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		x := domain.Secret{ID: domain.NewID(), Name: ask.Name, Label: ask.Label, Description: ar.Reason, CreatedAt: now, UpdatedAt: now}
		if x.Label == "" {
			x.Label = x.Name
		}
		if !in.AllBots {
			x.BotIDs = []string{bot.ID}
		}
		if err := s.Store.CreateSecret(ctx, x, value); err != nil {
			return err
		}
		if bot.SecretIDs == nil {
			return nil // the bot may use every secret that is open to it
		}
		ids := append(append([]string{}, bot.SecretIDs...), x.ID)
		if _, err := s.Bots.Update(ctx, bot.ID, domain.BotInput{SecretIDs: domain.Optional[[]string]{Set: true, Value: ids}}); err != nil {
			_ = s.Store.DeleteSecret(ctx, x.ID) // a secret nobody can use helps nobody
			return err
		}
		return nil
	})
	if err != nil {
		return toNotFound(err, "approval")
	}
	writeJSON(w, 200, ar)
	return nil
}

// askAgain gives an ended request back to its bot.
func (s *Server) askAgain(w http.ResponseWriter, r *http.Request) error {
	ar, err := s.Engine.AskAgain(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "approval")
	}
	writeJSON(w, 200, ar)
	return nil
}

func (s *Server) getApprovalSettings(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, s.Approvals.Settings(r.Context()))
	return nil
}

func (s *Server) patchApprovalSettings(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		WaitSeconds *int64 `json:"waitSeconds"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.WaitSeconds != nil {
		if err := s.Approvals.SetSettings(r.Context(), domain.ApprovalSettings{WaitSeconds: *in.WaitSeconds}); err != nil {
			if errors.Is(err, approvals.ErrBadWait) {
				return invalidErr(err.Error())
			}
			return err
		}
	}
	return s.getApprovalSettings(w, r)
}
