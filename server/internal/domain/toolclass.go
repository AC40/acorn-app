package domain

type ToolClass struct {
	Effect               Effect `json:"effect,omitempty"`
	Asks                 Asks   `json:"asks,omitempty"`
	AsksUnlessAutonomous bool   `json:"asksUnlessAutonomous,omitempty"`
	SpokenYesIsEnough    bool   `json:"told,omitempty"`
	AtOnce               bool   `json:"atOnce,omitempty"`
}

type Effect string

const (
	Reads     Effect = "reads"
	Works     Effect = "works"
	Remembers Effect = "remembers"
	Steers    Effect = "steers"
	Sends     Effect = "sends"
	Moves     Effect = "moves"
	Hides     Effect = "hides"
	Controls  Effect = "controls"
	RunsShell Effect = "command"
	RunsCode  Effect = "script"
	Deletes   Effect = "deletes"
)

func (e Effect) Destroys() bool { return e == Deletes || e == RunsShell || e == RunsCode }

type Asks string

const (
	Always Asks = "always"
	Person Asks = "person"
)

func (c ToolClass) SendsEmail() bool { return c.Effect == Sends && c.Asks == Always }

func (c ToolClass) SendsAsUser() bool { return c.Effect == Sends && c.Asks == Person }
