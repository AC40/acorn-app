package runtime

import "testing"

func TestMCPTool(t *testing.T) {
	servers := []MCPServer{
		{Name: "acorn", Tools: []string{"memory", "routine_create", "routine_list"}, Loaded: []string{"memory", "routine_create"}},
		{Name: "acorn_", Tools: []string{"memory", "_put"}},
		{Name: "acorn_routine", Tools: []string{"create", "list"}},
		{Name: "acorn__x", Tools: []string{"memory"}},
		{Name: "my-files", Tools: []string{"read_all", "read__all", "x.y"}},
		{Name: "my_files", Tools: []string{"put"}},
		{Name: "a", Tools: []string{"b__c", "_d"}},
		{Name: "a__b", Tools: []string{"c"}},
		{Name: "a_", Tools: []string{"d"}},
	}
	for name, want := range map[string][2]string{
		"mcp__acorn__memory":           {"acorn", "memory"},
		"mcp__acorn__routine_create":   {"acorn", "routine_create"},
		"mcp__acorn__new_tool":         {"acorn", "new_tool"},
		"mcp__acorn___memory":          {"acorn_", "memory"},
		"mcp__acorn____put":            {"acorn_", "_put"},
		"mcp__acorn___other":           {},
		"mcp__acorn__x__memory":        {"acorn__x", "memory"},
		"mcp__acorn__x__other":         {},
		"mcp__my-files__read_all":      {"my-files", "read_all"},
		"mcp__my-files__read__all":     {"my-files", "read__all"},
		"mcp__my-files__x.y":           {"my-files", "x.y"},
		"mcp__a__b__c":                 {},
		"mcp__a___d":                   {},
		"mcp__github__create_issue":    {"github", "create_issue"},
		"mcp__github":                  {},
		"mcp____tool":                  {},
		"mcp__github__":                {},
		"mcp_acorn_memory":             {"acorn", "memory"},
		"mcp_acorn_routine_create":     {"acorn", "routine_create"},
		"mcp_acorn_routine_list":       {},
		"mcp_acorn_Memory":             {},
		"mcp_acorn__memory":            {},
		"mcp_my-files_read_all":        {},
		"mcp_my_files_put":             {},
		"mcp_github_create_issue":      {},
		"mcp_":                         {},
		"memory":                       {},
		"acorn/memory":                 {},
		"x mcp__acorn__memory":         {},
		"mcp__acorn__memory and more_": {"acorn", "memory and more_"},
	} {
		if server, tool := MCPTool(name, servers); server != want[0] || tool != want[1] {
			t.Errorf("%s: got %q %q, want %q", name, server, tool, want)
		}
	}
	twice := []MCPServer{{Name: "acorn", Tools: []string{"x_y"}, Loaded: []string{"x_y"}}, {Name: "acorn_x", Tools: []string{"y"}, Loaded: []string{"y"}}}
	if server, tool := MCPTool("mcp_acorn_x_y", twice); server != "" || tool != "" {
		t.Errorf("a name that fits two tools gives %q %q", server, tool)
	}
	if server, tool := MCPTool("mcp_acorn_memory", nil); server != "" || tool != "" {
		t.Errorf("without servers: %q %q", server, tool)
	}
}
