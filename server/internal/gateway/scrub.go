package gateway

import (
	"encoding/json"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/mcpx"
	"acorn/internal/vault"
)

// scrubResult takes secrets out of every text of a tool result: all its
// content, structured content and _meta. A result that cannot be checked is
// kept back.
func scrubResult(sc *vault.Scrubber, res *mcp.CallToolResult) *mcp.CallToolResult {
	if sc.Empty() {
		return res
	}
	// Pictures and sound are checked as they are: in their base64 form a
	// short secret can appear by chance.
	bare := *res
	bare.Content = slices.Clone(res.Content)
	data := make([][]byte, len(bare.Content))
	for i, c := range bare.Content {
		switch v := c.(type) {
		case *mcp.ImageContent:
			n := *v
			data[i], n.Data = sc.Bytes(v.Data), nil
			bare.Content[i] = &n
		case *mcp.AudioContent:
			n := *v
			data[i], n.Data = sc.Bytes(v.Data), nil
			bare.Content[i] = &n
		case *mcp.EmbeddedResource:
			if v.Resource != nil && len(v.Resource.Blob) > 0 {
				n, r := *v, *v.Resource
				data[i], r.Blob = sc.Bytes(r.Blob), nil
				n.Resource = &r
				bare.Content[i] = &n
			}
		}
	}
	var out mcp.CallToolResult
	b, err := json.Marshal(&bare)
	if err == nil {
		b, err = sc.JSON(b)
	}
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil || len(out.Content) != len(data) {
		return mcpx.ErrorResult("The result was kept back: it could not be checked for secrets.")
	}
	for i, c := range out.Content {
		if data[i] == nil {
			continue
		}
		switch v := c.(type) {
		case *mcp.ImageContent:
			v.Data = data[i]
		case *mcp.AudioContent:
			v.Data = data[i]
		case *mcp.EmbeddedResource:
			v.Resource.Blob = data[i]
		}
	}
	return &out
}
