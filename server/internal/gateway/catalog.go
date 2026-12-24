package gateway

// ConnectionTemplate is a well-known MCP server the user can add in a few
// taps. Every entry was checked against the live service or package
// registry on 2026-12-17 (see Verified).
type ConnectionTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Transport, URL, Command, Args, Headers, Env prefill a Connection.
	// Values can hold {{secret:NAME}} placeholders the user fills by adding
	// that secret; Args can hold {{input:ID}} for a Needs entry of kind
	// "input".
	Transport string      `json:"transport"`
	URL       string      `json:"url,omitempty"`
	Command   string      `json:"command,omitempty"`
	Args      []string    `json:"args,omitempty"`
	Headers   []NameValue `json:"headers,omitempty"`
	Env       []NameValue `json:"env,omitempty"`
	// Auth is "oauth" (press Sign in), "header" (API key in a header),
	// "env" (API key in the environment) or "none".
	Auth string `json:"auth"`
	// Needs lists what the user must provide, in plain words.
	Needs []Requirement `json:"needs"`
	// Requires lists software the server needs (for stdio servers).
	Requires []string `json:"requires,omitempty"`
	DocsURL  string   `json:"docsUrl"`
	Verified string   `json:"verified"`
}

// Requirement is one thing the user must provide.
type Requirement struct {
	// Kind is "signin", "secret" or "input".
	Kind string `json:"kind"`
	// ID is the secret name (kind "secret") or input id (kind "input").
	ID          string `json:"id,omitempty"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// URL is where to get it (API key page), when there is one.
	URL string `json:"url,omitempty"`
}

// Catalog returns the built-in connection templates.
func Catalog() []ConnectionTemplate {
	return []ConnectionTemplate{
		{
			ID: "kernel", Name: "Kernel",
			Description: "Cloud browsers for your bots: start remote Chrome sessions, run Playwright code in them and manage browser apps.",
			Transport:   "http", URL: "https://mcp.onkernel.com/mcp", Auth: "oauth",
			Needs: []Requirement{{Kind: "signin", Label: "Kernel account",
				Description: "Press Sign in and log in to Kernel. Acorn registers itself and keeps the token encrypted."}},
			DocsURL: "https://www.kernel.sh/docs", Verified: "2026-12-17: OAuth 2.1 with dynamic client registration and PKCE S256 (auth.onkernel.com)",
		},
		{
			ID: "executor", Name: "Executor",
			Description: "The tools you connected in Executor (apps, skills, automations) for your bots, through one MCP server.",
			Transport:   "http", URL: "https://mcp.executor.sh/mcp", Auth: "oauth",
			Needs: []Requirement{{Kind: "signin", Label: "Executor account",
				Description: "Press Sign in and log in to Executor. Acorn registers itself and keeps the token encrypted."}},
			DocsURL: "https://executor.sh/docs", Verified: "2026-12-18: endpoint answers 401 with RFC 9728 metadata; dynamic client registration and PKCE S256 (executor.sh/api/auth); it accepts only https or loopback return addresses. The sign-in itself was not run.",
		},
		{
			ID: "playwright", Name: "Playwright browser",
			Description: "A headless Chromium on the server that bots can drive: open pages, click, type, fill forms, take snapshots and screenshots.",
			Transport:   "stdio", Command: "npx", Args: []string{"-y", "@playwright/mcp@latest", "--headless", "--isolated", "--browser", "chromium"}, Auth: "none",
			Needs: []Requirement{},
			// --browser chromium: without it Playwright MCP looks for Google
			// Chrome in /opt/google/chrome, which servers (and arm64 Linux)
			// usually lack. "chromium" uses Playwright's own Chrome for Testing.
			Requires: []string{"Node.js 18 or newer", "Chromium for Playwright (npx -y playwright@latest install --with-deps chromium)"},
			DocsURL:  "https://github.com/microsoft/playwright-mcp", Verified: "2026-12-17: npm @playwright/mcp 0.0.87",
		},
		{
			ID: "github", Name: "GitHub",
			Description: "Repositories, issues, pull requests, code search and Actions through GitHub's hosted MCP server.",
			Transport:   "http", URL: "https://api.githubcopilot.com/mcp/", Auth: "header",
			Headers: []NameValue{{Name: "Authorization", Value: "Bearer {{secret:GITHUB_TOKEN}}"}},
			Needs: []Requirement{{Kind: "secret", ID: "GITHUB_TOKEN", Label: "GitHub personal access token",
				Description: "Create a fine-grained token with access to the repositories the bot should use, and save it as the secret GITHUB_TOKEN.",
				URL:         "https://github.com/settings/personal-access-tokens/new"}},
			DocsURL:  "https://github.com/github/github-mcp-server",
			Verified: "2026-12-17: endpoint answers 401 with RFC 9728 metadata; its OAuth server (github.com) has no dynamic registration, so a token is used",
		},
		{
			ID: "notion", Name: "Notion",
			Description: "Search, read, create and update pages and databases in your Notion workspace.",
			Transport:   "http", URL: "https://mcp.notion.com/mcp", Auth: "oauth",
			Needs: []Requirement{{Kind: "signin", Label: "Notion account",
				Description: "Press Sign in and choose the workspace and pages the bot may use."}},
			DocsURL: "https://developers.notion.com/docs/mcp", Verified: "2026-12-17: OAuth with dynamic client registration and PKCE S256",
		},
		{
			ID: "linear", Name: "Linear",
			Description: "Find, create and update Linear issues, projects and comments.",
			Transport:   "http", URL: "https://mcp.linear.app/mcp", Auth: "oauth",
			Needs: []Requirement{{Kind: "signin", Label: "Linear account",
				Description: "Press Sign in and allow access to your Linear workspace."}},
			DocsURL: "https://linear.app/docs/mcp", Verified: "2026-12-17: OAuth with dynamic client registration and PKCE S256",
		},
		{
			ID: "resend", Name: "Email (Resend)",
			Description: "Send email from your own domain, manage contacts and broadcasts through Resend's hosted MCP server.",
			Transport:   "http", URL: "https://mcp.resend.com/mcp", Auth: "header",
			Headers: []NameValue{{Name: "Authorization", Value: "Bearer {{secret:RESEND_API_KEY}}"}},
			Needs: []Requirement{{Kind: "secret", ID: "RESEND_API_KEY", Label: "Resend API key",
				Description: "Create an API key in Resend (and verify a sending domain there), then save the key as the secret RESEND_API_KEY.",
				URL:         "https://resend.com/api-keys"}},
			DocsURL: "https://github.com/resend/resend-mcp", Verified: "2026-12-17: endpoint answers 401 without a key; npm resend-mcp 2.38.0",
		},
		{
			ID: "imap", Name: "Email (any IMAP mailbox)",
			Description: "For most people Settings › Connections is better: the address is entered once and several bots can use it. This connection runs a program of its own to search, read, move, archive and draft email in one IMAP mailbox (Gmail, iCloud, Outlook, Fastmail, your own server) with an app password. It moves mail only into folders that already exist; create folders such as Later in your mail app.",
			Transport:   "stdio", Command: "npx", Args: []string{"-y", "imap-mcp@5"}, Auth: "env",
			Env: []NameValue{
				{Name: "IMAP_HOST", Value: "{{input:host}}"},
				{Name: "IMAP_PORT", Value: "{{input:port}}"},
				{Name: "IMAP_USERNAME", Value: "{{input:username}}"},
				{Name: "IMAP_PASSWORD", SecretRef: "IMAP_PASSWORD"},
				{Name: "IMAP_USE_SSL", Value: "true"},
			},
			Needs: []Requirement{
				{Kind: "input", ID: "host", Label: "IMAP server", Description: "For example imap.gmail.com, imap.mail.me.com or outlook.office365.com."},
				{Kind: "input", ID: "port", Label: "Port", Description: "Usually 993."},
				{Kind: "input", ID: "username", Label: "Email address", Description: "The address you sign in with."},
				{Kind: "secret", ID: "IMAP_PASSWORD", Label: "App password",
					Description: "Create an app password for your mail account (Gmail: Google Account › Security › App passwords; iCloud: appleid.apple.com) and save it as the secret IMAP_PASSWORD. Your normal password usually does not work."},
			},
			Requires: []string{"Node.js 22.20+ or 24.5+"},
			DocsURL:  "https://github.com/langmail/imap-mcp", Verified: "2026-12-17: npm imap-mcp 5.0.2 (stdio; search, move, archive, drafts)",
		},
		{
			ID: "filesystem", Name: "Files on the server",
			Description: "Read, write, move and search files inside one folder on the server that you choose.",
			Transport:   "stdio", Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-filesystem", "{{input:folder}}"}, Auth: "none",
			Needs: []Requirement{{Kind: "input", ID: "folder", Label: "Folder",
				Description: "The full path of the folder the bot may use, for example /srv/acorn/shared. Nothing outside it is reachable."}},
			Requires: []string{"Node.js 18 or newer"},
			DocsURL:  "https://github.com/modelcontextprotocol/servers/tree/main/src/filesystem", Verified: "2026-12-17: npm @modelcontextprotocol/server-filesystem 2.4.3",
		},
		{
			ID: "fetch", Name: "Fetch web pages",
			Description: "Download a web page and turn it into clean Markdown the bot can read.",
			Transport:   "stdio", Command: "uvx", Args: []string{"mcp-server-fetch"}, Auth: "none",
			Needs:    []Requirement{},
			Requires: []string{"uv (https://docs.astral.sh/uv/)"},
			DocsURL:  "https://github.com/modelcontextprotocol/servers/tree/main/src/fetch", Verified: "2026-12-17: PyPI mcp-server-fetch 2026.12.11",
		},
		{
			ID: "brave-search", Name: "Brave Search",
			Description: "Web, news, image, video and local search with the Brave Search API.",
			Transport:   "stdio", Command: "npx", Args: []string{"-y", "@brave/brave-search-mcp-server"}, Auth: "env",
			Env: []NameValue{{Name: "BRAVE_API_KEY", SecretRef: "BRAVE_API_KEY"}},
			Needs: []Requirement{{Kind: "secret", ID: "BRAVE_API_KEY", Label: "Brave Search API key",
				Description: "Get a key (there is a free plan) and save it as the secret BRAVE_API_KEY.",
				URL:         "https://api-dashboard.search.brave.com/app/keys"}},
			Requires: []string{"Node.js 18 or newer"},
			DocsURL:  "https://github.com/brave/brave-search-mcp-server", Verified: "2026-12-17: npm @brave/brave-search-mcp-server 2.2.0 (stdio by default)",
		},
	}
}

// Templates returns the catalog (method form for the API layer), with
// T3 Code first when it runs on this machine.
func (s *Service) Templates() []ConnectionTemplate {
	if t := s.T3Template(); t != nil {
		return append([]ConnectionTemplate{*t}, Catalog()...)
	}
	return Catalog()
}
