import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Answers on an approval card")
struct ApprovalCardTests {
    private func request(_ more: String = "") throws -> ApprovalRequest {
        try AcornJSON.decoder.decode(ApprovalRequest.self, from: Data(#"""
        {"id":"a","botId":"b","threadId":"t","itemId":"i","turnId":"u","title":"Send an email","kind":"mail","risk":"low","options":[],"state":"pending",
         "createdAt":"2026-12-18T12:00:00Z"\#(more)}
        """#.utf8))
    }

    @Test func aMailIsNotChangedWhileARuleIsChosen() throws {
        let r = try request()
        #expect(ApprovalCard.canEditEmail(r, busy: false, panel: .none))
        #expect(ApprovalCard.canEditEmail(r, busy: false, panel: .deny))
        #expect(!ApprovalCard.canEditEmail(r, busy: false, panel: .always))
        #expect(!ApprovalCard.canEditEmail(r, busy: true, panel: .none))
    }

    @Test func aChangedMailMakesNoRule() throws {
        let r = try request(#","ruleChoices":[{"id":"tool","title":"Emails","match":{"kind":"mail"}}]"#)
        #expect(ApprovalCard.canMakeRule(r, changed: false, maySetUp: true))
        #expect(!ApprovalCard.canMakeRule(r, changed: true, maySetUp: true))
        #expect(!ApprovalCard.canMakeRule(r, changed: false, maySetUp: false))
        #expect(try !ApprovalCard.canMakeRule(request(), changed: false, maySetUp: true))
    }

    @Test func aBotSendsTheUserOnlyToASafeAddress() {
        #expect(SecretRequestForm.safeLink(fromBot: "https://github.com/settings/tokens")?.host() == "github.com")
        for bad in [nil, "", "http://github.com", "acorn://pair?url=x", "javascript:alert(1)", "file:///etc/passwd", "https://", "https:github.com", "github.com"] as [String?] {
            #expect(SecretRequestForm.safeLink(fromBot: bad) == nil, "\(bad ?? "none")")
        }
    }

    #if os(macOS)
    private func height(_ view: some View) -> CGFloat { NSHostingView(rootView: view.frame(width: 360)).fittingSize.height }

    @Test func aMessageToApproveIsNeverCut() {
        func height(lines: Int) -> CGFloat {
            self.height(OutgoingText(lines: [], people: ["mia@example.com"], text: Array(repeating: "A line of the message.", count: lines).joined(separator: "\n")))
        }
        #expect(height(lines: 80) > height(lines: 40) * 1.6)
    }

    @Test func aLongCommandToApproveIsWrapped() throws {
        func height(_ command: String) throws -> CGFloat {
            var r = try request()
            r.kind = .execute
            return self.height(ApprovalPreviewBlock(request: r, preview: command))
        }
        #expect(try height("ls " + String(repeating: "folder ", count: 30) + "; rm -rf x") > height("ls") + 30)
    }
    #endif

    @Test func anExactRuleStaysExactUntilItsTextChanges() {
        let old = RuleMatch(kind: "execute", pattern: "rm *.log", exact: true)
        func saved(_ from: RuleMatch, _ pattern: String) -> RuleMatch { RuleSheet.match(from: from, kind: "execute", server: "", tool: "", pattern: pattern) }
        #expect(saved(old, "rm *.log") == old)
        #expect(saved(old, "rm *").exact == nil)
        #expect(saved(RuleMatch(kind: "execute", pattern: "rm *"), "rm *").exact == nil)
    }

    @Test func saysHowLongTheNewRuleCounts() throws {
        func words(_ end: String?) throws -> String {
            var r = try request(#","decidedBy":"iPhone","ruleId":"r1""#)
            r.state = .allowed
            r.ruleEnd = end
            return ApprovalWords.state(r)
        }
        #expect(try words(nil) == "Always allowed on iPhone")
        #expect(try words("always") == "Always allowed on iPhone")
        #expect(try words("hour") == "Allowed for 1 hour on iPhone")
        #expect(try words("today") == "Allowed for today on iPhone")
        #expect(try words("task") == "Allowed until this is done on iPhone")
        #expect(try words("week") == "Allowed on iPhone")
    }
}
