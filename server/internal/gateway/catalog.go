package gateway

import "acorn/internal/domain"

// Catalog returns the built-in connection templates.
func Catalog() []domain.ConnectionTemplate {
	list := []domain.ConnectionTemplate{
		// Checked on 2026-12-17: OAuth 2.1 with dynamic client registration and PKCE S256 (auth.onkernel.com).
		{
			ID: "kernel", Name: "Kernel",
			Description: "Cloud browsers for your bots: start remote Chrome sessions, run Playwright code in them and manage browser apps.",
			Input:       domain.ConnectionInput{Name: "Kernel", Transport: "http", URL: domain.Ptr("https://mcp.onkernel.com/mcp")},
			Auth:        "oauth",
			Needs: []domain.TemplateNeed{{Kind: "signin", Label: "Kernel account",
				Description: "Press Sign in and log in to Kernel. Acorn registers itself and keeps the token encrypted."}},
			DocsURL: domain.Ptr("https://www.kernel.sh/docs"),
		},
		// Checked on 2026-12-18: endpoint answers 401 with RFC 9728 metadata; dynamic client registration and PKCE S256 (executor.sh/api/auth); it accepts only https or loopback return addresses. The sign-in itself was not run.
		{
			ID: "executor", Name: "Executor",
			Description: "The tools you connected in Executor (apps, skills, automations) for your bots, through one MCP server.",
			Input:       domain.ConnectionInput{Name: "Executor", Transport: "http", URL: domain.Ptr("https://mcp.executor.sh/mcp")},
			Auth:        "oauth",
			Needs: []domain.TemplateNeed{{Kind: "signin", Label: "Executor account",
				Description: "Press Sign in and log in to Executor. Acorn registers itself and keeps the token encrypted."}},
			DocsURL: domain.Ptr("https://executor.sh/docs"),
		},
		// Checked on 2026-12-17: npm @playwright/mcp 0.0.87.
		{
			ID: "playwright", Name: "Playwright browser",
			Description: "A headless Chromium on the server that bots can drive: open pages, click, type, fill forms, take snapshots and screenshots. The server needs Node.js and once: npx -y playwright@latest install --with-deps chromium",
			// --browser chromium: without it Playwright MCP looks for Google
			// Chrome in /opt/google/chrome, which servers (and arm64 Linux)
			// usually lack. "chromium" uses Playwright's own Chrome for Testing.
			Input:   domain.ConnectionInput{Name: "Playwright browser", Transport: "stdio", Command: domain.Ptr("npx"), Args: []string{"-y", "@playwright/mcp@latest", "--headless", "--isolated", "--browser", "chromium"}},
			Auth:    "none",
			Needs:   []domain.TemplateNeed{},
			DocsURL: domain.Ptr("https://github.com/microsoft/playwright-mcp"),
		},
		// Checked on 2026-12-17: endpoint answers 401 with RFC 9728 metadata; its OAuth server (github.com) has no dynamic registration, so a token is used.
		{
			ID: "github", Name: "GitHub",
			Description: "Repositories, issues, pull requests, code search and Actions through GitHub's hosted MCP server.",
			Input: domain.ConnectionInput{Name: "GitHub", Transport: "http", URL: domain.Ptr("https://api.githubcopilot.com/mcp/"),
				Headers: []domain.NameValue{{Name: "Authorization", Value: domain.Ptr("Bearer {{secret:GITHUB_TOKEN}}")}}},
			Auth: "header",
			Needs: []domain.TemplateNeed{{Kind: "secret", ID: domain.Ptr("GITHUB_TOKEN"), Label: "GitHub personal access token",
				Description: "Create a fine-grained token with access to the repositories the bot should use, and save it as the secret GITHUB_TOKEN.",
				URL:         domain.Ptr("https://github.com/settings/personal-access-tokens/new")}},
			DocsURL: domain.Ptr("https://github.com/github/github-mcp-server"),
		},
		// Checked on 2026-12-17: OAuth with dynamic client registration and PKCE S256.
		{
			ID: "notion", Name: "Notion",
			Description: "Search, read, create and update pages and databases in your Notion workspace.",
			Input:       domain.ConnectionInput{Name: "Notion", Transport: "http", URL: domain.Ptr("https://mcp.notion.com/mcp")},
			Auth:        "oauth",
			Needs: []domain.TemplateNeed{{Kind: "signin", Label: "Notion account",
				Description: "Press Sign in and choose the workspace and pages the bot may use."}},
			DocsURL: domain.Ptr("https://developers.notion.com/docs/mcp"),
		},
		// Checked on 2026-12-17: OAuth with dynamic client registration and PKCE S256.
		{
			ID: "linear", Name: "Linear",
			Description: "Find, create and update Linear issues, projects and comments.",
			Input:       domain.ConnectionInput{Name: "Linear", Transport: "http", URL: domain.Ptr("https://mcp.linear.app/mcp")},
			Auth:        "oauth",
			Needs: []domain.TemplateNeed{{Kind: "signin", Label: "Linear account",
				Description: "Press Sign in and allow access to your Linear workspace."}},
			DocsURL: domain.Ptr("https://linear.app/docs/mcp"),
		},
		// Checked on 2026-12-17: endpoint answers 401 without a key; npm resend-mcp 2.38.0.
		{
			ID: "resend", Name: "Email (Resend)",
			Description: "Send email from your own domain, manage contacts and broadcasts through Resend's hosted MCP server.",
			Input: domain.ConnectionInput{Name: "Email (Resend)", Transport: "http", URL: domain.Ptr("https://mcp.resend.com/mcp"),
				Headers: []domain.NameValue{{Name: "Authorization", Value: domain.Ptr("Bearer {{secret:RESEND_API_KEY}}")}}},
			Auth: "header",
			Needs: []domain.TemplateNeed{{Kind: "secret", ID: domain.Ptr("RESEND_API_KEY"), Label: "Resend API key",
				Description: "Create an API key in Resend (and verify a sending domain there), then save the key as the secret RESEND_API_KEY.",
				URL:         domain.Ptr("https://resend.com/api-keys")}},
			DocsURL: domain.Ptr("https://github.com/resend/resend-mcp"),
		},
		// Checked on 2026-12-17: npm imap-mcp 5.0.2 (stdio; search, move, archive, drafts).
		{
			ID: "imap", Name: "Email (any IMAP mailbox)",
			Description: "For most people Settings › Connections is better: the address is entered once and several bots can use it. This connection runs a program of its own to search, read, move, archive and draft email in one IMAP mailbox (Gmail, iCloud, Outlook, Fastmail, your own server) with an app password. It moves mail only into folders that already exist; create folders such as Later in your mail app. The server needs Node.js 22.20 or newer.",
			Input: domain.ConnectionInput{Name: "Email (any IMAP mailbox)", Transport: "stdio", Command: domain.Ptr("npx"), Args: []string{"-y", "imap-mcp@5"},
				Env: []domain.NameValue{
					{Name: "IMAP_HOST", Value: domain.Ptr("{{input:host}}")},
					{Name: "IMAP_PORT", Value: domain.Ptr("{{input:port}}")},
					{Name: "IMAP_USERNAME", Value: domain.Ptr("{{input:username}}")},
					{Name: "IMAP_PASSWORD", SecretRef: domain.Ptr("IMAP_PASSWORD")},
					{Name: "IMAP_USE_SSL", Value: domain.Ptr("true")},
				}},
			Auth: "env",
			Needs: []domain.TemplateNeed{
				{Kind: "input", ID: domain.Ptr("host"), Label: "IMAP server", Description: "For example imap.gmail.com, imap.mail.me.com or outlook.office365.com."},
				{Kind: "input", ID: domain.Ptr("port"), Label: "Port", Description: "Usually 993."},
				{Kind: "input", ID: domain.Ptr("username"), Label: "Email address", Description: "The address you sign in with."},
				{Kind: "secret", ID: domain.Ptr("IMAP_PASSWORD"), Label: "App password",
					Description: "Create an app password for your mail account (Gmail: Google Account › Security › App passwords; iCloud: appleid.apple.com) and save it as the secret IMAP_PASSWORD. Your normal password usually does not work."},
			},
			DocsURL: domain.Ptr("https://github.com/langmail/imap-mcp"),
		},
		// Checked on 2026-12-17: npm @modelcontextprotocol/server-filesystem 2.4.3.
		{
			ID: "filesystem", Name: "Files on the server",
			Description: "Read, write, move and search files inside one folder on the server that you choose.",
			Input:       domain.ConnectionInput{Name: "Files on the server", Transport: "stdio", Command: domain.Ptr("npx"), Args: []string{"-y", "@modelcontextprotocol/server-filesystem", "{{input:folder}}"}},
			Auth:        "none",
			Needs: []domain.TemplateNeed{{Kind: "input", ID: domain.Ptr("folder"), Label: "Folder",
				Description: "The full path of the folder the bot may use, for example /srv/acorn/shared. Nothing outside it is reachable."}},
			DocsURL: domain.Ptr("https://github.com/modelcontextprotocol/servers/tree/main/src/filesystem"),
		},
		// Checked on 2026-12-17: PyPI mcp-server-fetch 2026.12.11.
		{
			ID: "fetch", Name: "Fetch web pages",
			Description: "Download a web page and turn it into clean Markdown the bot can read.",
			Input:       domain.ConnectionInput{Name: "Fetch web pages", Transport: "stdio", Command: domain.Ptr("uvx"), Args: []string{"mcp-server-fetch"}},
			Auth:        "none",
			Needs:       []domain.TemplateNeed{},
			DocsURL:     domain.Ptr("https://github.com/modelcontextprotocol/servers/tree/main/src/fetch"),
		},
		// Checked on 2026-12-17: npm @brave/brave-search-mcp-server 2.2.0 (stdio by default).
		{
			ID: "brave-search", Name: "Brave Search",
			Description: "Web, news, image, video and local search with the Brave Search API.",
			Input: domain.ConnectionInput{Name: "Brave Search", Transport: "stdio", Command: domain.Ptr("npx"), Args: []string{"-y", "@brave/brave-search-mcp-server"},
				Env: []domain.NameValue{{Name: "BRAVE_API_KEY", SecretRef: domain.Ptr("BRAVE_API_KEY")}}},
			Auth: "env",
			Needs: []domain.TemplateNeed{{Kind: "secret", ID: domain.Ptr("BRAVE_API_KEY"), Label: "Brave Search API key",
				Description: "Get a key (there is a free plan) and save it as the secret BRAVE_API_KEY.",
				URL:         domain.Ptr("https://api-dashboard.search.brave.com/app/keys")}},
			DocsURL: domain.Ptr("https://github.com/brave/brave-search-mcp-server"),
		},
	}
	for i := range list {
		list[i].Secrets = []string{}
		for _, n := range list[i].Needs {
			if n.Kind == "secret" {
				list[i].Secrets = append(list[i].Secrets, *n.ID)
			}
		}
	}
	return list
}

// Templates returns the catalog, with T3 Code first when it runs on this
// machine.
func (s *Service) Templates() []domain.ConnectionTemplate {
	if t := s.t3Template(); t != nil {
		return append([]domain.ConnectionTemplate{*t}, Catalog()...)
	}
	return Catalog()
}
