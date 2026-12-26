import AcornKit
import Foundation
import Testing
@testable import AcornUI

@Suite("Names of kinds of tools")
struct ToolKindNameTests {
    @Test func aRuleNamesItsKind() {
        #expect(ToolKind.title(of: "mcp") == "MCP" && ToolKind.title(of: "execute") == "Execute")
        #expect(ToolKind.title(of: "teleport") == "Teleport", "A newer server may know more kinds")
    }

    private func row(_ match: String) throws -> RuleRow {
        let json = #"{"id":"r","match":\#(match),"action":"allow","description":"","createdAt":"2026-01-01T00:00:00Z","hits":0}"#
        return RuleRow(rule: try AcornJSON.decoder.decode(ApprovalRule.self, from: Data(json.utf8)), showsScope: false)
    }

    @Test func anAbbreviationKeepsItsCapitalsInASentence() throws {
        #expect(try row(#"{"kind":"mcp"}"#).humanMatch == "Every MCP action")
        #expect(try row(#"{"kind":"execute"}"#).humanMatch == "Every execute action")
    }

    @Test func aServerWithTheNameOfItsKindIsSaidOnce() throws {
        #expect(try row(#"{"kind":"acorn","server":"acorn","tool":"send_file"}"#).matchText == "acorn › send_file")
        #expect(try row(#"{"kind":"mcp","server":"github"}"#).matchText == "MCP › github")
    }
}
