package memory

import (
	"encoding/json"

	"acorn/internal/domain"
)

func UserWrote(it domain.Item) bool {
	var d domain.UserMessageData
	if len(it.Data) > 0 && json.Unmarshal(it.Data, &d) != nil {
		return false
	}
	return it.Kind == domain.KindUserMessage && it.Author.Type == domain.AuthorUser &&
		!d.Prepared && d.Others == "" && (d.Source == nil || d.Source.Kind != domain.SourceEmail)
}
