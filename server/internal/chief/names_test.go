package chief

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/senders"
)

// named is a mail that says that the promise to somebody is over. The user gave
// only a name, and anybody can write under any name.
type named struct {
	who    string        // the person of the promise
	copied []string      // From lines in the copied mail
	before []string      // mails of four days ago; "to x" is one of the user
	ago    time.Duration // when they came, if not four days ago
	now    string        // the mail that starts the run
	me     []string      // the user's mail accounts, else the one at the studio
	forged bool          // the mail server says so
	warns  bool          // Acorn warned of the sender when one of them came
	asks   bool          // the next brief asks if it is over
	closes bool
}

// Only the address that the user has chosen for this name ends the promise. A
// mail from the user's own company makes the brief ask.
func TestWhoCanEndAPromiseToAName(t *testing.T) {
	t.Parallel()
	const aziz, second = "Tarek Aziz <" + tarek + ">", "Tarek Aziz <t.aziz@studio.example>"
	const fake, madeUp = "Anna Muster <" + eve + ">", "Anna Muster <anna.muster@studio.example>"
	again := func(who, from string) named { return named{who: who, before: []string{from}, now: from} }
	colleague := func(who, from string) named {
		c := again(who, from)
		c.asks = true
		return c
	}
	cases := map[string]named{
		// The user wrote to this address first, and its
		// first answer brings the name.
		"the user wrote to it before": {who: "Tarek Aziz", before: []string{"to info@studio.example"}, now: "Tarek Aziz <info@studio.example>", closes: true},

		// Eve takes the name of Anna. When the user has written to her, for
		// example to ask who she is, the brief asks, too.
		"Anna is known, then a stranger takes her name":   {who: "Anna Muster", before: []string{"Anna Muster <" + anna + ">", "Newsletter <" + eve + ">"}, now: fake, warns: true},
		"the stranger was there before Anna":              {who: "Anna Muster", before: []string{"Newsletter <" + eve + ">", "Anna Muster <" + anna + ">"}, now: fake, warns: true},
		"the user asked her who she is":                   {who: "Anna Muster", before: []string{"Anna Muster <" + anna + ">", "to " + anna, fake, "to " + eve}, now: fake, warns: true, asks: true},
		"the same, and only the first name fits":          {who: "Anna Muster", before: []string{"Anna Muster <" + anna + ">", "to " + anna, "Anna Schmidt <" + eve + ">", "to " + eve}, now: "Anna Schmidt <" + eve + ">", asks: true},
		"Anna is only in the copied mail":                 {who: "Anna Muster", copied: []string{"Anna Muster <" + anna + ">"}, before: []string{fake, "to " + eve}, now: fake, warns: true, asks: true},
		"Anna is only in the copied mail, eight days ago": {who: "Anna Muster", copied: []string{"Anna Muster <" + anna + ">"}, ago: 8 * 24 * time.Hour, before: []string{fake}, now: fake, warns: true},
		// "com" is a part of the address and no word of the name.
		"a newsletter with a word of the address": {who: "Anna Muster <anna@muster.com>", ago: 8 * 24 * time.Hour, before: []string{"Deals.com <news@deals-shop.example>"}, now: "Deals.com <news@deals-shop.example>"},

		// A stranger with the name of a colleague.
		"another domain":              again("Tarek Aziz", "Tarek Aziz <tarek@evil.example>"),
		"a subdomain":                 again("Tarek Aziz", "Tarek Aziz <tarek@mail.studio.example>"),
		"a longer domain":             again("Tarek Aziz", "Tarek Aziz <tarek@studio.example.evil.example>"),
		"an ending like it":           again("Tarek Aziz", "Tarek Aziz <tarek@evilstudio.example>"),
		"a point at the end":          again("Tarek Aziz", "Tarek Aziz <tarek@studio.example.>"),
		"the address as the name":     again("Tarek Aziz", `"Tarek Aziz tarek@studio.example" <eve@evil.example>`),
		"brackets in the name":        again("Tarek Aziz", `"Tarek Aziz <tarek@studio.example>" <eve@evil.example>`),
		"two At signs":                again("Tarek Aziz", `Tarek Aziz <"eve@evil.example"@studio.example>`),
		"forged":                      {who: "Tarek Aziz", before: []string{aziz}, now: aziz, forged: true},
		"free mail as second account": {who: "Tarek Aziz", me: []string{me, "me@gmail.com"}, before: []string{"Tarek Aziz <eve@gmail.com>"}, now: "Tarek Aziz <eve@gmail.com>"},
		// The server of the company does not say that a mail is forged.
		"a made-up address in the company": colleague("Anna Muster", madeUp),

		// A colleague ends nothing by the name alone, not even the full one.
		"the full name":            colleague("Tarek Aziz", aziz),
		"a first name":             colleague("Tarek", aziz),
		"last name first":          colleague("Tarek Aziz", "Aziz, Tarek <"+tarek+">"),
		"accents":                  colleague("Jürgen Müller", "Juergen Müller, Jürgen <jm@studio.example>"),
		"the company in the work":  colleague("Tarek Aziz (Studio)", aziz),
		"capitals in the From":     colleague("Tarek Aziz", "TAREK AZIZ <Tarek@Studio.Example>"),
		"the company in the name":  colleague("Tarek Aziz", "Tarek Aziz | Studio <"+tarek+">"),
		"the second account":       {who: "Tarek Aziz", me: []string{"me@gmail.com", me}, before: []string{aziz}, now: aziz, asks: true},
		"another colleague":        {who: "Tarek Aziz", before: []string{aziz, "Jana Roth <jana@studio.example>"}, now: "Jana Roth <jana@studio.example>", asks: true},
		"the same first name":      colleague("Tarek Aziz", "Tarek Schmidt <ts@studio.example>"),
		"an address of only today": {who: "Tarek Aziz", now: aziz, asks: true},
		"known for 23 hours":       {who: "Tarek Aziz", ago: 23 * time.Hour, before: []string{aziz}, now: aziz, asks: true},
		"a new name from today":    {who: "Tarek Aziz", before: []string{"Jana Roth <jana@studio.example>"}, now: "Tarek Aziz <jana@studio.example>", asks: true},
		"no name before today":     {who: "Tarek Aziz", before: []string{"info@studio.example"}, now: "Tarek Aziz <info@studio.example>", asks: true},

		// Two words in both are no full name.
		"the company in both":     colleague("Jana Roth, Studio Example GmbH", "Tarek Aziz - Studio Example <"+tarek+">"),
		"von der":                 colleague("Anna von der Heide", "Jan von der Leyen <jan@studio.example>"),
		"a double first name":     colleague("Anna Maria Schmidt", "Anna Maria Weber <amw@studio.example>"),
		"a title and a last name": colleague("Prof. Peter Weber", "Prof. Max Weber <max@studio.example>"),
		// One of two people does not end it for both.
		"this one and another":      colleague("Anna Muster and Tarek Aziz", aziz),
		"the assistant of this one": colleague("Jana Roth (assistant of Tarek Aziz)", aziz),

		// A second address in the company with the name of a known person.
		"both with the plain name":                 {who: "Tarek Aziz", before: []string{aziz, second}, now: second, asks: true},
		"the first has the company in the name":    {who: "Tarek Aziz", before: []string{"Tarek Aziz - Studio <" + tarek + ">", second}, now: second, asks: true},
		"the first has a middle name":              {who: "Tarek Aziz", before: []string{"Tarek M. Karim Aziz <" + tarek + ">", second}, now: second, asks: true},
		"the first is only in the copied mail":     {who: "Tarek Aziz", copied: []string{"Aziz, Tarek <" + tarek + ">"}, before: []string{second}, now: second, asks: true},
		"the first is a customer and no colleague": {who: "Anna Muster", before: []string{"Anna Muster - Muster GmbH <" + anna + ">", "Anna Muster <anna@studio.example>"}, now: "Anna Muster <anna@studio.example>", asks: true},
	}
	// Customers of the user's mail provider are no colleagues. With a provider
	// that Acorn does not know the brief asks, but nothing is closed.
	for d, known := range map[string]bool{
		"gmail.com": true, "web.de": true, "gmx.net": true, "outlook.com": true, "icloud.com": true,
		"freemail.hu": false, "inbox.lv": false, "sapo.pt": false, "azet.sk": false, "duck.com": false,
	} {
		from := "Anna Muster <eve@" + d + ">"
		cases["the same provider, "+d] = named{who: "Anna Muster", me: []string{"me@" + d}, before: []string{from}, now: from, asks: !known}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f, look := senderFixture(t, c.copied...)
			if c.me != nil {
				f.mail.accounts = nil
				for _, a := range c.me {
					f.mail.accounts = append(f.mail.accounts, domain.MailAccount{ID: a, Address: a})
				}
			}
			today := f.now
			if c.ago == 0 {
				c.ago = 4 * 24 * time.Hour
			}
			f.now = today.Add(-c.ago)
			said := ""
			for _, from := range c.before {
				if to, ok := strings.CutPrefix(from, "to "); ok {
					f.see(look, "Me <"+me+">", to)
				} else {
					said += f.see(look, from, me)
				}
				f.now = f.now.Add(time.Minute)
			}
			f.now = today
			w := f.promise(c.who, "2030-03-20 17:00")
			said += look.Look(t.Context(), senders.Mail{Key: domain.NewID(), From: c.now, To: []string{me}, At: f.now, Account: me, Forged: c.forged})
			if c.warns && !strings.Contains(said, "WARNING") {
				t.Errorf("no warning: %q", said)
			}
			from := strings.ToLower(mailbox.AddressOf(c.now))
			if c.forged {
				from = "somebody unknown" // as routines writes it
			}
			f.user, f.from = false, mailFrom(from)
			f.mail.letters = []domain.Letter{{ID: "x", From: c.now, To: me, Text: "The contract is not needed.", At: f.now, Forged: c.forged}}
			out := f.call(NameMail, "work_done", map[string]any{"id": w.ID, "how": "not needed"})
			got := f.stored(w.ID)
			if closed := got.State == domain.WorkDone; closed != c.closes {
				t.Errorf("closed: %v: %s", closed, out)
			}
			if asks := got.ClaimState == domain.ClaimedDone; asks != c.asks {
				t.Errorf("the brief asks: %v: %s", asks, out)
			}
		})
	}
}
