package domain

// ChatList is how the user arranged the list of bots and groups. It is kept
// on the server so that every device shows the same list. A chat is a bot
// or a group, named by its id.
type ChatList struct {
	// Pins are the pinned chats, top first.
	Pins     []string      `json:"pins"`
	Sections []ChatSection `json:"sections"`
	// Chats has an entry only for chats that differ from the default.
	Chats map[string]ChatPlace `json:"chats"`
}

// ChatSection is a named, foldable part of the list.
type ChatSection struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folded bool   `json:"folded"`
}

// ChatPlace is the list state of one chat.
type ChatPlace struct {
	SectionID string `json:"sectionId,omitempty"`
	Hidden    bool   `json:"hidden,omitempty"`
	Muted     bool   `json:"muted,omitempty"`
}

// ChatPlaceInput changes the list state of one chat; missing fields stay.
type ChatPlaceInput struct {
	Pinned    *bool            `json:"pinned"`
	SectionID Optional[string] `json:"sectionId"`
	Hidden    *bool            `json:"hidden"`
	Muted     *bool            `json:"muted"`
}

// ChatSectionInput makes or changes a section; missing fields stay.
type ChatSectionInput struct {
	Name   *string `json:"name"`
	Folded *bool   `json:"folded"`
	// Index moves the section to this place (0 = first).
	Index *int `json:"index"`
	// ChatIDs puts these chats into a new section.
	ChatIDs []string `json:"chatIds"`
}
