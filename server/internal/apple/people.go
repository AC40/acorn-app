package apple

import (
	"context"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"acorn/internal/tools"
)

type labeled struct {
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
}

type wireContact struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Nickname     string    `json:"nickname,omitempty"`
	Organization string    `json:"organization,omitempty"`
	JobTitle     string    `json:"jobTitle,omitempty"`
	Phones       []labeled `json:"phones,omitempty"`
	Emails       []labeled `json:"emails,omitempty"`
	Addresses    []labeled `json:"addresses,omitempty"`
	URLs         []labeled `json:"urls,omitempty"`
	Related      []labeled `json:"related,omitempty"`
	Birthday     string    `json:"birthday,omitempty"`
	Me           bool      `json:"isTheUser,omitempty"`
}

type contactArgs struct {
	ID           string     `json:"id"`
	GivenName    *string    `json:"givenName"`
	FamilyName   *string    `json:"familyName"`
	Organization *string    `json:"organization"`
	JobTitle     *string    `json:"jobTitle"`
	Phones       *[]labeled `json:"phones"`
	Emails       *[]labeled `json:"emails"`
	Birthday     *string    `json:"birthday"`
	Device       string     `json:"device"`
}

func contactProps() props {
	values := func(d string) props {
		return props{"type": "array", "description": d, "items": props{"type": "object", "additionalProperties": false, "required": []string{"value"},
			"properties": props{"label": str("home, work, mobile or another word."), "value": str("The value.")}}}
	}
	return props{"givenName": str("First name."), "familyName": str("Last name."), "organization": str("Company."), "jobTitle": str("Job title."),
		"phones": values("Phone numbers with country code."), "emails": values("Email addresses."), "birthday": str("1990-03-05, or --03-05 without the year.")}
}

// birthdayText is a birthday as people write it on the card.
func birthdayText(v string) string {
	if v == "" {
		return "(removed)"
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t.Format("2 January 2006")
	}
	if t, err := time.Parse("2006-01-02", "2000"+strings.TrimPrefix(v, "-")); err == nil {
		return t.Format("2 January")
	}
	return v
}

var birthday = regexp.MustCompile(`^(\d{4}|-)-\d{2}-\d{2}$`)

func (a contactArgs) fields() (props, []string, error) {
	p, lines := props{}, []string{}
	text := func(key, label string, v *string) {
		if v != nil {
			p[key] = *v
			lines = append(lines, label+": "+*v)
		}
	}
	text("givenName", "First name", a.GivenName)
	text("familyName", "Last name", a.FamilyName)
	text("organization", "Company", a.Organization)
	text("jobTitle", "Job title", a.JobTitle)
	many := func(key, label string, v *[]labeled) {
		if v == nil {
			return
		}
		p[key] = *v
		if len(*v) == 0 {
			lines = append(lines, label+": (all removed)")
		}
		for _, x := range *v {
			l := label
			if x.Label != "" {
				l += " (" + x.Label + ")"
			}
			lines = append(lines, l+": "+x.Value)
		}
	}
	many("phones", "Phone", a.Phones)
	many("emails", "Email", a.Emails)
	if a.Emails != nil {
		for _, e := range *a.Emails {
			if _, err := address(e.Value); err != nil {
				return nil, nil, err
			}
		}
	}
	if a.Birthday != nil {
		if *a.Birthday != "" && !birthday.MatchString(*a.Birthday) {
			return nil, nil, errorf("birthday must look like 1990-03-05, or --03-05 without the year.")
		}
		p["birthday"] = *a.Birthday
		lines = append(lines, "Birthday: "+birthdayText(*a.Birthday))
	}
	return p, lines, nil
}

func (s *Service) contactTools() []tools.Tool {
	create := contactProps()
	create["device"] = str(deviceHelp)
	update := contactProps()
	update["id"] = str("Contact id.")
	return []tools.Tool{
		tool("contact_find", "Find a contact", "Find people in the user's contacts by name, company, phone number or email address.", reads,
			schema(props{"query": str("A name, company, number or address, or a part of it."), "limit": num("Default 10, at most 50."), "cursor": str(cursorHelp), "device": str(deviceHelp)}, "query"), s.contactFind),
		tool("contact_read", "Read a contact", "Read one contact with addresses, birthday and related people.", reads, schema(props{"id": str("Contact id.")}, "id"), s.contactRead),
		tool("contact_create", "Add a contact", "Add a person or company to the user's contacts.", changes, schema(create), s.contactCreate),
		tool("contact_update", "Change a contact", "Change a contact. Fields you leave out stay. phones and emails replace the whole list, so include the ones to keep.", changes, schema(update, "id"), s.contactUpdate),
	}
}

func (s *Service) contactFind(ctx context.Context, call tools.Call, a struct {
	Query, Cursor, Device string
	Limit                 int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "contact_find", "Find a contact"); err != nil {
		return tools.Result{}, err
	}
	if strings.TrimSpace(a.Query) == "" {
		return tools.Result{}, errorf("query is empty. Give a name, company, number or address.")
	}
	var out struct {
		Items []wireContact `json:"items"`
		Next  string        `json:"next"`
	}
	d, err := s.askPage(ctx, request{call: call, kind: Contacts, action: "contact_find", device: a.Device,
		params: props{"query": strings.TrimSpace(a.Query), "limit": limitOr(a.Limit, 10, 50)}}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, c := range out.Items {
		c.ID = tagID(d, c.ID)
		c.Addresses, c.URLs, c.Related = nil, nil, nil
		rows[i] = c
	}
	head := props{"device": d.Name}
	if len(rows) == 0 && d.Kinds[Contacts].Permission == PermLimited {
		head["note"] = "The user shares only some contacts with Acorn on this device, so the person can exist and still not be found."
	}
	return tools.Text(table(head, "contacts", rows, nextCursor(d, out.Next))), nil
}

func (s *Service) contact(ctx context.Context, call tools.Call, id string) (Device, wireContact, error) {
	var c wireContact
	d, err := s.askID(ctx, id, "id", request{call: call, kind: Contacts, action: "contact"}, &c)
	c.ID = tagID(d, c.ID)
	return d, c, err
}

func (s *Service) contactRead(ctx context.Context, call tools.Call, a struct{ ID string }) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "contact_read", "Read a contact"); err != nil {
		return tools.Result{}, err
	}
	_, c, err := s.contact(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(compact(c)), nil
}

func (s *Service) contactCreate(ctx context.Context, call tools.Call, a contactArgs) (tools.Result, error) {
	p, lines, err := a.fields()
	if err != nil {
		return tools.Result{}, err
	}
	name := strings.TrimSpace(deref(a.GivenName) + " " + deref(a.FamilyName))
	if name == "" {
		name = strings.TrimSpace(deref(a.Organization))
	}
	if name == "" {
		return tools.Result{}, errorf("Give at least a givenName, a familyName or an organization.")
	}
	r := request{call: call, kind: Contacts, action: "contact_create", params: p, device: a.Device, write: true}
	if r.device, err = s.reachable(ctx, r); err != nil {
		return tools.Result{}, err
	}
	if err := s.allow(ctx, call, card{tool: "contact_create", title: "Add a contact: " + clip(name, 80), preview: strings.Join(lines, "\n"), effect: changes}); err != nil {
		return tools.Result{}, err
	}
	var c wireContact
	d, err := s.ask(ctx, r, &c)
	if err != nil {
		return tools.Result{}, err
	}
	c.ID = tagID(d, c.ID)
	return tools.Text("Added. " + compact(c)), nil
}

func (s *Service) contactUpdate(ctx context.Context, call tools.Call, a contactArgs) (tools.Result, error) {
	_, cur, err := s.contact(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	p, lines, err := a.fields()
	if err != nil {
		return tools.Result{}, err
	}
	if len(p) == 0 {
		return tools.Result{}, errorf("Nothing to change: give at least one field besides id.")
	}
	// The lists are replaced: the card names what goes away.
	gone := func(label string, old []labeled, now *[]labeled) {
		if now == nil {
			return
		}
		for _, o := range old {
			kept := false
			for _, n := range *now {
				kept = kept || n.Value == o.Value
			}
			if !kept {
				lines = append(lines, "Removes "+label+": "+o.Value)
			}
		}
	}
	gone("phone", cur.Phones, a.Phones)
	gone("email", cur.Emails, a.Emails)
	if err := s.allow(ctx, call, card{tool: "contact_update", title: "Change the contact: " + clip(cur.Name, 80), preview: strings.Join(lines, "\n"), effect: changes}); err != nil {
		return tools.Result{}, err
	}
	var c wireContact
	d, err := s.askID(ctx, a.ID, "id", request{call: call, kind: Contacts, action: "contact_update", params: p, write: true}, &c)
	if err != nil {
		return tools.Result{}, err
	}
	c.ID = tagID(d, c.ID)
	return tools.Text("Changed. " + compact(c)), nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// address checks one email address and returns it without a name.
func address(v string) (string, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(v))
	if err != nil || strings.ContainsAny(v, "\r\n") {
		return "", errorf("%q is not an email address. Find the address first (contact_find or mail_search); do not guess it.", v)
	}
	return a.Address, nil
}

// --- notes ---

type wireNote struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Folder         string    `json:"folder"`
	Account        string    `json:"account"`
	Changed        time.Time `json:"changed"`
	Created        time.Time `json:"created"`
	Snippet        string    `json:"snippet"`
	Locked         bool      `json:"locked"`
	Pinned         bool      `json:"pinned"`
	Text           string    `json:"text"`
	Length         int       `json:"length"`
	Offset         int       `json:"offset"`
	HasAttachments bool      `json:"hasAttachments"`
}

type noteRow struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Folder         string `json:"folder,omitempty"`
	Account        string `json:"account,omitempty"`
	Changed        string `json:"changed"`
	Created        string `json:"created,omitempty"`
	Locked         bool   `json:"locked,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
	HasAttachments bool   `json:"hasAttachments,omitempty"`
	Snippet        string `json:"snippet,omitempty"`
	Text           string `json:"text,omitempty"`
	NextOffset     int    `json:"nextOffset,omitempty"`
}

func (n wireNote) row(d Device, loc *time.Location) noteRow {
	r := noteRow{ID: tagID(d, n.ID), Title: n.Title, Folder: n.Folder, Account: n.Account, Changed: local(n.Changed, loc), Created: local(n.Created, loc),
		Locked: n.Locked, Pinned: n.Pinned, HasAttachments: n.HasAttachments, Snippet: clip(n.Snippet, 200), Text: n.Text}
	if end := n.Offset + len([]rune(n.Text)); n.Text != "" && end < n.Length {
		r.NextOffset = end
	}
	return r
}

const offsetHelp = "For a long text: the nextOffset of the last result."

func (s *Service) noteTools() []tools.Tool {
	return []tools.Tool{
		tool("note_search", "Search notes", "Search the user's Notes app by words in the title or text, last changed first. Without a query: the notes changed last.", reads,
			schema(props{"query": str("Words that must all be in the note."), "folder": str("Only this folder (name)."), "limit": num("Default 20, at most 100."), "cursor": str(cursorHelp), "device": str(deviceHelp)}), s.noteSearch),
		tool("note_read", "Read a note", "Read the text of a note. A locked note cannot be read.", reads, schema(props{"id": str("Note id."), "offset": num(offsetHelp)}, "id"), s.noteRead),
		tool("note_create", "Add a note", "Add a new note to the user's Notes app. Existing notes cannot be changed: that could break their drawings, tables and attachments.", changes,
			schema(props{"title": str("First line."), "text": str("The note, plain text."), "folder": str("Folder name (default: the user's default folder)."), "device": str(deviceHelp)}, "title", "text"), s.noteCreate),
	}
}

func (s *Service) noteSearch(ctx context.Context, call tools.Call, a struct {
	Query, Folder, Cursor, Device string
	Limit                         int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "note_search", "Search notes"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	var out struct {
		Items []wireNote `json:"items"`
		Next  string     `json:"next"`
		// Missing counts notes that are in iCloud but not on that Mac yet.
		Missing int `json:"missing"`
	}
	d, err := s.askPage(ctx, request{call: call, kind: Notes, action: "note_search", device: a.Device,
		params: props{"query": a.Query, "folder": a.Folder, "limit": limitOr(a.Limit, 20, 100)}}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, n := range out.Items {
		rows[i] = n.row(d, loc)
	}
	head := props{"timeZone": loc.String()}
	if out.Missing > 0 {
		head["note"] = fmt.Sprintf("%d notes are in iCloud but not on %s yet, so this search did not see them. If the user misses a note, ask them to open the Notes app on %s and leave it open for some minutes.", out.Missing, d.Name, d.Name)
	}
	return s.fromOthers(ctx, call, Notes, d, table(head, "notes", rows, nextCursor(d, out.Next))), nil
}

func (s *Service) noteRead(ctx context.Context, call tools.Call, a struct {
	ID     string
	Offset int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "note_read", "Read a note"); err != nil {
		return tools.Result{}, err
	}
	var n wireNote
	d, err := s.askID(ctx, a.ID, "id", request{call: call, kind: Notes, action: "note", params: props{"offset": max(a.Offset, 0), "limit": textPage}}, &n)
	if err != nil {
		return tools.Result{}, err
	}
	if n.Locked {
		return tools.Result{}, errorf("This note is locked with a password, so only the user can read it in the Notes app.")
	}
	return s.fromOthers(ctx, call, Notes, d, compact(n.row(d, s.loc(ctx)))), nil
}

// textPage is how many characters of a long text one call returns.
const textPage = 16000

func (s *Service) noteCreate(ctx context.Context, call tools.Call, a struct{ Title, Text, Folder, Device string }) (tools.Result, error) {
	if strings.TrimSpace(a.Title) == "" {
		return tools.Result{}, errorf("title is missing.")
	}
	// Models like to repeat the title as the first line; the note has it already.
	if first, rest, _ := strings.Cut(a.Text, "\n"); strings.EqualFold(strings.TrimSpace(strings.TrimLeft(first, "# ")), strings.TrimSpace(a.Title)) {
		a.Text = strings.TrimLeft(rest, "\n")
	}
	r := request{call: call, kind: Notes, action: "note_create", device: a.Device, write: true, params: props{"title": a.Title, "text": a.Text, "folder": a.Folder}}
	var err error
	if r.device, err = s.reachable(ctx, r); err != nil {
		return tools.Result{}, err
	}
	preview := a.Title + "\n\n" + a.Text
	if a.Folder != "" {
		preview = "Folder: " + a.Folder + "\n\n" + preview
	}
	if err := s.allow(ctx, call, card{tool: "note_create", title: "Add a note: " + clip(a.Title, 80), preview: preview, effect: changes}); err != nil {
		return tools.Result{}, err
	}
	d, err := s.ask(ctx, r, nil)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(fmt.Sprintf("Added the note %q on %s.", a.Title, d.Name)), nil
}
