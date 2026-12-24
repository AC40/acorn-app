import Testing
import Foundation
@testable import AcornKit

@Suite("Approvals")
struct ApprovalTests {
    func req(_ id: String, bot: String = "b1", thread: String = "t1", _ more: [String: Any] = [:]) -> ApprovalRequest {
        var j: [String: Any] = ["id": id, "botId": bot, "threadId": thread, "title": "Run a command", "kind": "execute", "risk": "low",
                                "options": [], "state": "pending", "createdAt": "2026-12-20T10:00:0\(id.count % 10)Z"]
        j.merge(more) { $1 }
        return try! AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: j))
    }

    @Test func detailsDecodeAndOldServersWork() {
        let old = req("a", ["title": "bot_delete: @poet", "kind": "acorn", "server": "acorn", "tool": "bot_delete"])
        #expect(!old.hasDetails && old.canAlwaysAllow && old.warnings.isEmpty && old.ruleChoices.isEmpty)
        #expect(old.wish == "delete bot: @poet")
        let new = req("a", ["summary": "run a command on the server", "preview": "ls", "expiresAt": "2026-12-20T10:30:00Z",
                            "because": ["kind": "preset", "text": "Careful asks.", "preset": "careful"],
                            "warnings": [["kind": "irreversible", "text": "Can't be undone"], ["kind": "from-the-future", "text": "Hm"]],
                            "ruleChoices": [["id": "exact", "title": "Only this command", "match": ["kind": "execute", "pattern": "ls", "exact": true]]]])
        #expect(new.warnings.map(\.kind) == [.irreversible, .other])
        #expect(new.ruleChoices.first?.match.exact == true && new.because?.kind == .preset && new.expiresAt != nil)
        #expect(!req("a", ["summary": "x", "noRule": "No rule can cover this."]).canAlwaysAllow)
        // The command stays visible even when the sentence holds its letters.
        #expect(new.extraPreview == "ls")
        #expect(req("a", ["kind": "edit", "summary": "change the file ~/a.md", "preview": "/srv/bots/ada/home/a.md"]).extraPreview == nil)
    }

    @Test func emailRoundTrip() throws {
        let a = req("m", ["editable": "email", "input": ["from": "bot@x.org", "to": ["a@x.org"], "subject": "Hi", "text": "Hello"]])
        #expect(a.editableEmail == EmailEdit(to: ["a@x.org"], subject: "Hi", text: "Hello"))
        #expect(req("m", ["input": ["to": ["a@x.org"]]]).editableEmail == nil)
        #expect(EmailEdit.addresses("a@x.org, Bea <b@x.org>;\n c@x.org,") == ["a@x.org", "Bea <b@x.org>", "c@x.org"])
        // Nothing extra goes out for a plain decision: old servers get what they know.
        let plain = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(ApprovalDecisionRequest(.deny, answer: "no"))) as? [String: String]
        #expect(plain == ["decision": "deny", "note": "no"])
    }

    @Test func expiryText() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        func t(_ s: TimeInterval) -> String? { ApprovalExpiry.text(now + s, now: now, locale: Locale(identifier: "en_GB"), timeZone: .gmt) }
        #expect(ApprovalExpiry.text(nil) == nil)
        #expect(t(-5) == "Ending now" && t(30) == "Less than a minute left" && t(25 * 60 + 5) == "25 min left")
        #expect(t(3600 + 120) == "1 h 2 min left" && t(4 * 3600 + 60) == "4 h left")
        #expect(t(8 * 3600)?.hasPrefix("Open until ") == true)
        #expect(ApprovalExpiry.isClose(now + 200, now: now) && !ApprovalExpiry.isClose(now + 400, now: now) && !ApprovalExpiry.isClose(nil))
        #expect(ApprovalSettings.choices.map(ApprovalSettings.title) == ["30 minutes", "2 hours", "8 hours", "24 hours", "Until answered"])
    }

    @Test func stacksJoinOnlyYesNoRequestsOfOneBotAndThread() {
        let a = req("a"), bb = req("bb"), q = req("ccc", ["kind": "question"]), s = req("dddd", ["kind": "secret_request"])
        let other = req("e", bot: "b2"), group = req("f", thread: "t9"), done = req("g", ["state": "allowed"])
        let groups = ApprovalGroup.groups([bb, q, other, a, s, group, done])
        #expect(groups.map { $0.requests.map(\.id) } == [["a", "bb"], ["ccc"], ["e"], ["dddd"], ["f"], ["g"]])
        #expect(ApprovalGroup.groups([a]).map(\.id) == ["a"])
        // Nobody sends a text with "Allow all" that they have not read.
        let mail = req("h", ["kind": "apple", "tool": "mail_send"]), bots = req("i", ["editable": "email"])
        #expect(ApprovalGroup.groups([a, mail, bots, bb]).map { $0.requests.count } == [2, 1, 1])
    }

    @Test func mixedRiskIsSaid() {
        let calm = req("a"), undo = req("b", ["warnings": [["kind": "irreversible", "text": "Can't be undone"]]])
        #expect(ApprovalMix.warning([calm, calm]) == nil)
        #expect(ApprovalMix.warning([calm, undo]) == "1 of these 2 needs a closer look: 1× Can't be undone.")
        // The one that deletes is said first, also when all read a secret.
        let secret: [String: Any] = ["kind": "secret", "text": "Reads the secret"]
        let rm = req("r", ["warnings": [secret, ["kind": "irreversible", "text": "Can't be undone"]]])
        let read = req("s", ["warnings": [secret]])
        #expect(ApprovalMix.warning([read, rm, read]) == "Look at these first: 1× Can't be undone, 3× Reads the secret.")
        #expect(ApprovalMix.warning([undo, undo])?.hasPrefix("Look at these first") == true)
        #expect(ApprovalMix.warning([calm, req("c", ["risk": "medium"])]) != nil)
        #expect(ApprovalMix.warning([calm, req("c", ["risk": "high"])])?.contains("High risk") == true)
    }

    @Test func lineDiff() {
        #expect(TextDiff.lines("a", "a") == [])
        #expect(TextDiff.lines("", "a\nb") == [.added("a"), .added("b")])
        #expect(TextDiff.lines("a\nb\nc", "a\nx\nc") == [.same("a"), .removed("b"), .added("x"), .same("c")])
        let long = (1...20).map(String.init)
        var changed = long; changed[10] = "new"
        #expect(TextDiff.lines(long.joined(separator: "\n"), changed.joined(separator: "\n"), context: 1)
            == [.gap(9), .same("10"), .removed("11"), .added("new"), .same("12"), .gap(8)])
        // Two changes, and a big text stays quick.
        #expect(TextDiff.lines("a\nb\nc\nd\ne", "A\nb\nc\nd\nE", context: 0) == [.removed("a"), .added("A"), .gap(3), .removed("e"), .added("E")])
        let big = (0..<5000).map { "l\($0)" }.joined(separator: "\n"), rev = (0..<5000).map { "m\($0)" }.joined(separator: "\n")
        #expect(TextDiff.lines(big, rev).count == 10000)
    }

    @Test func secretRequestNotifiesWithoutAllow() {
        var p = NotificationPolicy()
        let t = NotificationPolicyTests()
        let a = req("s", ["kind": "secret_request", "reason": "To read issues", "secretRequest": ["name": "GH_TOKEN"], "createdAt": RFC3339.format(NotificationPolicyTests.now)])
        let alert = t.posts(p.handle(.approvalRequested(a), t.ctx())).first
        #expect(alert?.title == "Pip needs a secret" && alert?.body == "GH_TOKEN\nTo read issues" && alert?.approvalId == nil)
        let risky = req("r", ["summary": "run a command on the server", "preview": "rm -rf x", "warnings": [["kind": "irreversible", "text": "Can't be undone"]],
                              "createdAt": RFC3339.format(NotificationPolicyTests.now)])
        #expect(t.posts(p.handle(.approvalRequested(risky), t.ctx())).first?.body == "Can't be undone. Run a command on the server\nrm -rf x")
    }
}
