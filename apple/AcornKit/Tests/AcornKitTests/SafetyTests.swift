import Testing
import Foundation
@testable import AcornKit

@Suite("Safety check")
struct SafetyTests {
    func decision(_ more: [String: Any] = [:]) throws -> AutoDecision {
        var j: [String: Any] = ["id": "d", "at": "2026-12-22T10:00:00Z", "botId": "b", "kind": "execute", "title": "Run a command", "summary": "run a command",
                                "preview": "rm x", "decision": "deny", "by": "review", "reason": "No.", "requestId": "r", "input": NSNull()]
        j.merge(more) { $1 }
        return try AcornJSON.decoder.decode(AutoDecision.self, from: JSONSerialization.data(withJSONObject: j))
    }

    @Test func settingsSendNullForTheBotsOwnBrain() throws {
        let j = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(SafetySettings(review: .decide, strict: true))) as? [String: Any]
        #expect(j?["brain"] is NSNull && j?["review"] as? String == "decide" && j?["strict"] as? Bool == true)
        let read = try AcornJSON.decoder.decode(SafetySettings.self, from: Data(#"{"review":"from-the-future","strict":true,"brain":null}"#.utf8))
        #expect(read.review == .off && read.brain == nil)
    }

    @Test func onlyABlockOfTheCheckCanBeOverruled() throws {
        #expect(try decision().canOverrule)
        #expect(try !decision(["overruled": true]).canOverrule)
        #expect(try !decision(["by": "rule"]).canOverrule)
        #expect(try !decision(["decision": "allow"]).canOverrule)
        #expect(try decision().what == "Run a command")
        #expect(try decision().extraPreview == "rm x")
    }

    @Test func blockedCards() throws {
        func req(_ more: [String: Any]) throws -> ApprovalRequest {
            var j: [String: Any] = ["id": "a", "botId": "b", "threadId": "t", "title": "Run", "kind": "execute", "risk": "low", "options": [], "state": "denied",
                                    "decidedBy": "Safety check", "createdAt": "2026-12-22T10:00:00Z", "review": ["decision": "deny", "reason": "Sends your notes away."]]
            j.merge(more) { $1 }
            return try AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: j))
        }
        #expect(try req([:]).isBlockedByCheck)
        // A person who said no to an advised card is not the check.
        #expect(try !req(["decidedBy": "iPhone"]).isBlockedByCheck)
        #expect(try !req(["state": "allowed", "overruledBy": "Mac"]).isBlockedByCheck)
        #expect(try req(["because": ["kind": "outside", "text": "x"]]).because?.kind == .outside)
        #expect(try req([:]).outside.isEmpty)
    }

    @Test func filterAndNames() {
        let f = AutoDecisionFilter(botId: "b", by: .review, decision: .deny, query: "  rm ")
        #expect(f.items(before: "1_x").map { "\($0.name)=\($0.value ?? "")" } == ["botId=b", "by=review", "decision=deny", "q=rm", "before=1_x"])
        #expect(AutoDecisionFilter(botId: "b").isOpen && !f.isOpen)
        #expect(OutsideText.list(["a"]) == "a" && OutsideText.list(["a", "b"]) == "a and b" && OutsideText.list(["a", "b", "c", "d"]) == "a, b and 2 more")
    }
}
