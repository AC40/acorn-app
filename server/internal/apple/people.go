package apple

import (
	"context"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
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

type contactDraft struct {
	target
	GivenName    *string    `json:"givenName,omitempty"`
	FamilyName   *string    `json:"familyName,omitempty"`
	Organization *string    `json:"organization,omitempty"`
	JobTitle     *string    `json:"jobTitle,omitempty"`
	Phones       *[]labeled `json:"phones,omitempty"`
	Emails       *[]labeled `json:"emails,omitempty"`
	Birthday     *string    `json:"birthday,omitempty"`
}

type contactArgs struct {
	contactDraft
	ID     string `json:"id"`
	Device string `json:"device"`
}

func contactProps() tools.Props {
	values := func(d string) tools.Props {
		return tools.Props{"type": "array", "description": d, "items": tools.Props{"type": "object", "additionalProperties": false, "required": []string{"value"},
			"properties": tools.Props{"label": tools.Str("home, work, mobile or another word."), "value": tools.Str("The value.")}}}
	}
	return tools.Props{"givenName": tools.Str("First name."), "familyName": tools.Str("Last name."), "organization": tools.Str("Company."), "jobTitle": tools.Str("Job title."),
		"phones": values("Phone numbers with country code."), "emails": values("Email addresses."), "birthday": tools.Str("1990-03-05, or --03-05 without the year.")}
}

func birthdayText(v string) string {
	if v == "" {
		return "(removed)"
	}
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return t.Format("2 January 2006")
	}
	if t, err := time.Parse(time.DateOnly, "2000"+strings.TrimPrefix(v, "-")); err == nil {
		return t.Format("2 January")
	}
	return v
}

var birthday = regexp.MustCompile(`^(\d{4}|-)-\d{2}-\d{2}$`)

func (c contactDraft) lines() ([]string, error) {
	var lines []string
	text := func(label string, v *string) {
		if v != nil {
			lines = append(lines, label+": "+*v)
		}
	}
	text("First name", c.GivenName)
	text("Last name", c.FamilyName)
	text("Company", c.Organization)
	text("Job title", c.JobTitle)
	many := func(label string, v *[]labeled) {
		if v == nil {
			return
		}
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
	many("Phone", c.Phones)
	many("Email", c.Emails)
	if c.Emails != nil {
		for _, e := range *c.Emails {
			if _, err := address(e.Value); err != nil {
				return nil, err
			}
		}
	}
	if c.Birthday != nil {
		if *c.Birthday != "" && !birthday.MatchString(*c.Birthday) {
			return nil, errorf("birthday must look like 1990-03-05, or --03-05 without the year.")
		}
		lines = append(lines, "Birthday: "+birthdayText(*c.Birthday))
	}
	return lines, nil
}

func (s *Service) contactTools() []tools.Tool {
	create := contactProps()
	create["device"] = tools.Str(deviceHelp)
	update := contactProps()
	update["id"] = tools.Str("Contact id.")
	ts := tools.Merge([]tools.Tool{
		tool(s, "contact_find", "Find a contact", "Find people in the user's contacts by name, company, phone number or email address. With id: read that contact with addresses, birthday and related people.", reads, tools.Kept,
			tools.Schema(tools.Props{"query": tools.Str("A name, company, number or address, or a part of it."), "limit": tools.Int("Default 10, at most 50."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}, "query"), s.contactFind),
		tool(s, "contact_read", "Read a contact", "Read one contact with addresses, birthday and related people.", reads, tools.Kept, tools.Schema(tools.Props{"id": tools.Str("Contact id.")}, "id"), s.contactRead),
		tool(s, "contact_create", "Add a contact", "Add a person or company to the user's contacts.", changes, tools.Clean, tools.Schema(create), s.contactCreate),
		tool(s, "contact_update", "Change a contact", "Change a contact. Fields you leave out stay. phones and emails replace the whole list, so include the ones to keep.", changes, tools.Kept, tools.Schema(update, "id"), s.contactUpdate),
	}, tools.Tool{Name: "contact_find"}, tools.Props{"id": tools.Str("Read this contact.")})
	return tools.Merge(ts, tools.Tool{Name: "contact_save", Title: "Add or change a contact",
		Description: "Add a person or company to the user's contacts, or change one. With id it changes that contact: fields you leave out stay, but phones and emails replace the whole list, so include the ones to keep. Without id it adds a new contact. To change a person who is there, find the id first with contact_find.",
	}, tools.Props{"id": tools.Str("The contact to change. Leave it out to add one.")})
}

func (s *Service) contactFind(ctx context.Context, call tools.Call, a struct {
	Query, Cursor, Device string
	Limit                 int
}) (tools.Result, error) {
	if strings.TrimSpace(a.Query) == "" {
		return tools.Result{}, errorf("query is empty. Give a name, company, number or address.")
	}
	var out page[wireContact]
	d, err := s.askPage(ctx, tools.Props{"query": strings.TrimSpace(a.Query), "limit": limitOr(a.Limit, 10, 50)}, a.Cursor,
		request{call: call, kind: Contacts, action: "contact_find", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	for i := range out.Items {
		c := &out.Items[i]
		c.ID = tagID(d, c.ID)
		c.Addresses, c.URLs, c.Related = nil, nil, nil
	}
	head := tools.Props{"device": d.Name}
	if len(out.Items) == 0 && d.Kinds[Contacts].Permission == PermLimited {
		head["note"] = "The user shares only some contacts with Acorn on this device, so the person can exist and still not be found."
	}
	return tools.Text(tools.Table(head, "contacts", out.Items, tagID(d, out.Next))), nil
}

func (s *Service) contact(ctx context.Context, call tools.Call, id string) (Device, wireContact, error) {
	var c wireContact
	d, err := s.askID(ctx, id, "id", tools.Props{}, request{call: call, kind: Contacts, action: "contact"}, &c)
	c.ID = tagID(d, c.ID)
	return d, c, err
}

func (s *Service) contactRead(ctx context.Context, call tools.Call, a struct{ ID string }) (tools.Result, error) {
	_, c, err := s.contact(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(tools.Compact(c)), nil
}

func (s *Service) contactCreate(ctx context.Context, call tools.Call, a contactArgs) (tools.Result, error) {
	lines, err := a.lines()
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
	var c wireContact
	d, err := s.create(ctx, request{call: call, kind: Contacts, action: "contact_create", params: a.contactDraft, device: a.Device},
		card{title: "Add a contact: " + domain.Truncate(name, 80), preview: strings.Join(lines, "\n")}, &c)
	if err != nil {
		return tools.Result{}, err
	}
	c.ID = tagID(d, c.ID)
	return tools.Text("Added. " + tools.Compact(c)), nil
}

func (s *Service) contactUpdate(ctx context.Context, call tools.Call, a contactArgs) (tools.Result, error) {
	_, cur, err := s.contact(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	lines, err := a.lines()
	if err != nil {
		return tools.Result{}, err
	}
	if a.contactDraft == (contactDraft{}) {
		return tools.Result{}, errorf("Nothing to change: give at least one field besides id.")
	}
	gone := func(label string, old []labeled, now *[]labeled) {
		if now == nil {
			return
		}
		for _, o := range old {
			if !slices.ContainsFunc(*now, func(n labeled) bool { return n.Value == o.Value }) {
				lines = append(lines, "Removes "+label+": "+o.Value)
			}
		}
	}
	gone("phone", cur.Phones, a.Phones)
	gone("email", cur.Emails, a.Emails)
	var c wireContact
	d, err := s.change(ctx, a.ID, &a.contactDraft, request{call: call, kind: Contacts, action: "contact_update"},
		card{title: "Change the contact: " + domain.Truncate(cur.Name, 80), preview: strings.Join(lines, "\n")}, &c)
	if err != nil {
		return tools.Result{}, err
	}
	c.ID = tagID(d, c.ID)
	return tools.Text("Changed. " + tools.Compact(c)), nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func address(v string) (string, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(v))
	if err != nil || strings.ContainsAny(v, "\r\n") {
		return "", errorf("%q is not an email address. Find the address first (contact_find or mailbox_search); do not guess it.", v)
	}
	return a.Address, nil
}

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
	return noteRow{ID: tagID(d, n.ID), Title: n.Title, Folder: n.Folder, Account: n.Account, Changed: local(n.Changed, loc), Created: local(n.Created, loc),
		Locked: n.Locked, Pinned: n.Pinned, HasAttachments: n.HasAttachments, Snippet: domain.Truncate(n.Snippet, 200), Text: n.Text, NextOffset: nextOffset(n.Offset, n.Length)}
}

const offsetHelp = "For a long text: the nextOffset of the last result."

func (s *Service) noteTools() []tools.Tool {
	return tools.Merge([]tools.Tool{
		tool(s, "note_search", "Search notes", "Search the user's Notes app by words in the title or text, last changed first. Without a query: the notes changed last. With id: read the text of that note; a locked note cannot be read.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Words that must all be in the note."), "folder": tools.Str("Only this folder (name)."), "limit": tools.Int("Default 20, at most 100."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}), s.noteSearch),
		tool(s, "note_read", "Read a note", "Read the text of a note. A locked note cannot be read.", reads, tools.Others, tools.Schema(tools.Props{"id": tools.Str("Note id."), "offset": tools.Int(offsetHelp)}, "id"), s.noteRead),
		tool(s, "note_create", "Add a note", "Add a new note to the user's Notes app. Existing notes cannot be changed: that could break their drawings, tables and attachments.", changes, tools.Clean,
			tools.Schema(tools.Props{"title": tools.Str("First line."), "text": tools.Str("The note, plain text."), "folder": tools.Str("Folder name (default: the user's default folder)."), "device": tools.Str(deviceHelp)}, "title", "text"), s.noteCreate),
	}, tools.Tool{Name: "note_search"}, tools.Props{"id": tools.Str("Read this note."), "offset": tools.Int("With id: " + offsetHelp)})
}

func (s *Service) noteSearch(ctx context.Context, call tools.Call, a struct {
	Query, Folder, Cursor, Device string
	Limit                         int
}) (tools.Result, error) {
	loc := s.loc(ctx)
	var out struct {
		page[wireNote]
		Missing int `json:"missing"`
	}
	d, err := s.askPage(ctx, tools.Props{"query": a.Query, "folder": a.Folder, "limit": limitOr(a.Limit, 20, 100)}, a.Cursor,
		request{call: call, kind: Notes, action: "note_search", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]noteRow, len(out.Items))
	for i, n := range out.Items {
		rows[i] = n.row(d, loc)
	}
	head := tools.Props{"timeZone": loc.String()}
	if out.Missing > 0 {
		head["note"] = fmt.Sprintf("%d notes are in iCloud but not on %s yet, so this search did not see them. If the user misses a note, ask them to open the Notes app on %s and leave it open for some minutes.", out.Missing, d.Name, d.Name)
	}
	return s.fromOthers(ctx, call, Notes, d, tools.Table(head, "notes", rows, tagID(d, out.Next))), nil
}

func (s *Service) noteRead(ctx context.Context, call tools.Call, a struct {
	ID     string
	Offset int
}) (tools.Result, error) {
	var n wireNote
	d, err := s.askID(ctx, a.ID, "id", tools.Props{"offset": max(a.Offset, 0), "limit": textPage}, request{call: call, kind: Notes, action: "note"}, &n)
	if err != nil {
		return tools.Result{}, err
	}
	if n.Locked {
		return tools.Result{}, errorf("This note is locked with a password, so only the user can read it in the Notes app.")
	}
	return s.fromOthers(ctx, call, Notes, d, tools.Compact(n.row(d, s.loc(ctx)))), nil
}

type noteDraft struct {
	Title  string `json:"title"`
	Text   string `json:"text"`
	Folder string `json:"folder,omitempty"`
}

func (s *Service) noteCreate(ctx context.Context, call tools.Call, a struct {
	noteDraft
	Device string `json:"device"`
}) (tools.Result, error) {
	if strings.TrimSpace(a.Title) == "" {
		return tools.Result{}, errorf("title is missing.")
	}
	if first, rest, _ := strings.Cut(a.Text, "\n"); strings.EqualFold(strings.TrimSpace(strings.TrimLeft(first, "# ")), strings.TrimSpace(a.Title)) {
		a.Text = strings.TrimLeft(rest, "\n")
	}
	preview := a.Title + "\n\n" + a.Text
	if a.Folder != "" {
		preview = "Folder: " + a.Folder + "\n\n" + preview
	}
	d, err := s.create(ctx, request{call: call, kind: Notes, action: "note_create", device: a.Device, params: a.noteDraft},
		card{title: "Add a note: " + domain.Truncate(a.Title, 80), preview: preview}, nil)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(fmt.Sprintf("Added the note %q on %s.", a.Title, d.Name)), nil
}
