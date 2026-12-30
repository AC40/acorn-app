package runtime

import (
	"slices"
	"strings"
)

func MCPTool(name string, servers []MCPServer) (server, tool string) {
	rest, double := strings.CutPrefix(name, "mcp__")
	if !double {
		rest, double = strings.CutPrefix(name, "mcp_")
		if !double {
			return "", ""
		}
		return oneOf(servers, func(s MCPServer, t string) bool { return slices.Contains(s.Loaded, t) && rest == s.Name+"_"+t })
	}
	if server, tool = oneOf(servers, func(s MCPServer, t string) bool { return rest == s.Name+"__"+t }); server != "" {
		return server, tool
	}
	server, tool, _ = strings.Cut(rest, "__")
	if server == "" || tool == "" || tool[0] == '_' || strings.Contains(tool, "__") {
		return "", ""
	}
	return server, tool
}

func oneOf(servers []MCPServer, is func(s MCPServer, tool string) bool) (server, tool string) {
	for _, s := range servers {
		for _, t := range s.Tools {
			if !is(s, t) || s.Name == server && t == tool {
				continue
			}
			if server != "" {
				return "", ""
			}
			server, tool = s.Name, t
		}
	}
	return server, tool
}
