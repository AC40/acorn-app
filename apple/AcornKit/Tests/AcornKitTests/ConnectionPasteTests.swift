import Foundation
import Testing
@testable import AcornKit

@Suite("Pasted connections")
struct ConnectionPasteTests {
    @Test func webAddress() {
        let c = ConnectionPaste.parse("  https://mcp.executor.sh/mcp?connection=abc \n")
        #expect(c?.transport == .http)
        #expect(c?.url == "https://mcp.executor.sh/mcp?connection=abc")
        #expect(c?.name == "Executor")
        #expect(ConnectionPaste.parse("https://mcp.linear.app/mcp")?.name == "Linear")
        #expect(ConnectionPaste.parse("https://api.example.co.uk/mcp")?.name == "Example")
        #expect(ConnectionPaste.parse("http://127.0.0.1:8080/mcp")?.name == "Local server")
    }

    @Test func commandLine() {
        let c = ConnectionPaste.parse("BRAVE_API_KEY=abc npx -y @brave/brave-search-mcp-server --flag \"two words\"")
        #expect(c?.transport == .stdio)
        #expect(c?.command == "npx")
        #expect(c?.args == ["-y", "@brave/brave-search-mcp-server", "--flag", "two words"])
        #expect(c?.env == [NameValue(name: "BRAVE_API_KEY", value: "abc")])
        #expect(c?.name == "Brave Search")
        #expect(ConnectionPaste.parse("npx -y @playwright/mcp@latest --headless")?.name == "Playwright")
        #expect(ConnectionPaste.parse("uvx mcp-server-fetch")?.name == "Fetch")
        #expect(ConnectionPaste.parse("docker run -i --rm ghcr.io/acme/tools-mcp:1")?.command == "docker")
    }

    @Test func mcpAddCommands() {
        let http = ConnectionPaste.parse("claude mcp add --transport http executor https://mcp.executor.sh/mcp --header \"X-Key: secret value\"")
        #expect(http?.transport == .http)
        #expect(http?.name == "Executor")
        #expect(http?.url == "https://mcp.executor.sh/mcp")
        #expect(http?.headers == [NameValue(name: "X-Key", value: "secret value")])
        let stdio = ConnectionPaste.parse("claude mcp add airtable --env AIRTABLE_API_KEY=k -- npx -y airtable-mcp-server")
        #expect(stdio?.name == "Airtable")
        #expect(stdio?.command == "npx")
        #expect(stdio?.args == ["-y", "airtable-mcp-server"])
        #expect(stdio?.env == [NameValue(name: "AIRTABLE_API_KEY", value: "k")])
    }

    @Test func jsonConfigs() {
        let claude = ConnectionPaste.parse(#"{"mcpServers": {"github": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_TOKEN": "t"}}}}"#)
        #expect(claude?.name == "Github")
        #expect(claude?.command == "npx")
        #expect(claude?.args == ["-y", "@modelcontextprotocol/server-github"])
        #expect(claude?.env == [NameValue(name: "GITHUB_TOKEN", value: "t")])
        let vscode = ConnectionPaste.parse(#"{"servers": {"notion": {"type": "http", "url": "https://mcp.notion.com/mcp", "headers": {"Authorization": "Bearer x"}}}}"#)
        #expect(vscode?.transport == .http)
        #expect(vscode?.name == "Notion")
        #expect(vscode?.headers == [NameValue(name: "Authorization", value: "Bearer x")])
        // A fragment as docs show it, with a trailing comma.
        let fragment = ConnectionPaste.parse(#""kernel": { "url": "https://mcp.onkernel.com/mcp" },"#)
        #expect(fragment?.name == "Kernel")
        #expect(fragment?.url == "https://mcp.onkernel.com/mcp")
        let bare = ConnectionPaste.parse(#"{"command": "uvx mcp-server-fetch"}"#)
        #expect(bare?.command == "uvx")
        #expect(bare?.args == ["mcp-server-fetch"])
    }

    @Test func proseIsNotAConnection() {
        #expect(ConnectionPaste.parse("") == nil)
        #expect(ConnectionPaste.parse("Add this to your config!") == nil)
        #expect(ConnectionPaste.parse("add this to your config") == nil)
        #expect(ConnectionPaste.parse("my-mcp-server")?.command == "my-mcp-server")
        #expect(ConnectionPaste.parse("acme-mcp --stdio")?.args == ["--stdio"])
        #expect(ConnectionPaste.parse("/usr/local/bin/tool serve")?.name == "Tool")
        #expect(ConnectionPaste.parse("{\"hello\": 1}") == nil)
    }
}
