package domain

// Rights says what a device may do. The server enforces it for every route and
// every event (internal/api/rights.go).
type Rights string

const (
	RightsAll     Rights = "all"     // everything
	RightsApprove Rights = "approve" // chat, and allow or deny single requests
	RightsChat    Rights = "chat"    // chat only
)

var rightsLevel = map[Rights]int{RightsChat: 1, RightsApprove: 2, RightsAll: 3}

// Valid reports whether r is one of the known values.
func (r Rights) Valid() bool { return rightsLevel[r] > 0 }

// Cover reports whether a device with r may do what needs need. Unknown rights
// cover nothing, and an unknown need is covered by nothing.
func (r Rights) Cover(need Rights) bool {
	return r.Valid() && need.Valid() && rightsLevel[r] >= rightsLevel[need]
}

// DeviceSettings are the settings for all paired devices.
type DeviceSettings struct {
	// SignOutAfterDays signs out devices that were not used for so long;
	// 0 = never.
	SignOutAfterDays int `json:"signOutAfterDays"`
}
