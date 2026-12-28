package domain

type ChatList struct {
	Pins     []string             `json:"pins"`
	Sections []ChatSection        `json:"sections"`
	Chats    map[string]ChatPlace `json:"chats"`
}

type ChatSection struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folded bool   `json:"folded"`
}

type ChatPlace struct {
	SectionID string `json:"sectionId,omitempty"`
	Hidden    bool   `json:"hidden,omitempty"`
	Muted     bool   `json:"muted,omitempty"`
}

type ChatPlaceInput struct {
	Pinned    *bool            `json:"pinned"`
	SectionID Optional[string] `json:"sectionId"`
	Hidden    *bool            `json:"hidden"`
	Muted     *bool            `json:"muted"`
}

type ChatSectionInput struct {
	Name    *string  `json:"name"`
	Folded  *bool    `json:"folded"`
	Index   *int     `json:"index"`
	ChatIDs []string `json:"chatIds"`
}
