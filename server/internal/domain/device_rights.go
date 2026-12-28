package domain

type Rights string

const (
	RightsAll     Rights = "all"
	RightsApprove Rights = "approve"
	RightsChat    Rights = "chat"
)

var rightsLevel = map[Rights]int{RightsChat: 1, RightsApprove: 2, RightsAll: 3}

func (r Rights) Valid() bool { return rightsLevel[r] > 0 }

func (r Rights) Cover(need Rights) bool {
	return r.Valid() && need.Valid() && rightsLevel[r] >= rightsLevel[need]
}

type DeviceSettings struct {
	SignOutAfterDays int `json:"signOutAfterDays"`
}
