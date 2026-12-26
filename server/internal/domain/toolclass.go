package domain

// ToolClass is what a tool of Acorn can do and who has to say yes to it. It
// stands where the tool is defined, and the approvals read it. The zero value
// is a tool that says nothing about itself: it always asks, and it is checked
// like one that sends.
type ToolClass struct {
	Effect Effect `json:"effect,omitempty"`
	Asks   Asks   `json:"asks,omitempty"`
	// Told: the sentence of the card says all that the tool will do on the
	// user's computer, so a yes in a call is enough.
	Told bool `json:"told,omitempty"`
	// AtOnce: a tool that reads, answers from Acorn's own data and waits for
	// nobody, so several calls can run at the same time.
	AtOnce bool `json:"atOnce,omitempty"`
}

// Effect is the worst that a tool can do when a text that the bot has read,
// and not the user, is behind the call.
type Effect string

const (
	Reads     Effect = "reads"
	Works     Effect = "works"     // changes only the bot's own work, or what the user sees at once; or it asks its own question
	Remembers Effect = "remembers" // changes what the bot will believe
	Steers    Effect = "steers"    // changes what a bot does later
	Sends     Effect = "sends"     // something leaves Acorn: to people, sites, servers
	Moves     Effect = "moves"     // puts a mail where the user looks less often
	Hides     Effect = "hides"     // puts a mail into the bin or into spam
	Controls  Effect = "controls"  // acts on the user's own computer
	RunsShell Effect = "command"   // runs a command there; the command says how bad it is
	RunsCode  Effect = "script"    // runs a program there that nobody can judge by its words
	Deletes   Effect = "deletes"   // deletes or replaces
)

// Destroys reports whether what was there before can be gone afterwards.
func (e Effect) Destroys() bool { return e == Deletes || e == RunsShell || e == RunsCode }

// Asks is who has to say yes. With the zero value the rules of the user and the
// preset of the bot decide.
type Asks string

const (
	Always Asks = "always" // the user, or a rule of theirs
	Person Asks = "person" // the user, each single time: no rule can say yes
)

// SendsEmail: an email of a bot goes out. A rule can allow it, for exactly the
// people it goes to.
func (c ToolClass) SendsEmail() bool { return c.Effect == Sends && c.Asks == Always }

// SendsAsUser: a text goes out in the name of the user. The card shows who gets
// it and all of it.
func (c ToolClass) SendsAsUser() bool { return c.Effect == Sends && c.Asks == Person }
