import Testing
import Foundation
@testable import AcornKit

@Suite("Approvals")
struct ApprovalTests {
    func req(_ id: String, bot: String = "b1", thread: String = "t1", _ more: [String: Any] = [:]) -> ApprovalRequest {
        // The times follow the length of the id, so that a list has an order.
        approval(id, bot: bot, thread: thread, preview: nil, at: testNow + Double(id.count), more)
    }

    @Test func detailsDecode() {
        // Without a sentence of the server, the title makes one.
        let bare = req("a", ["title": "bot_delete: @poet", "kind": "acorn", "server": "acorn", "tool": "bot_delete"])
        #expect(bare.warnings.isEmpty && bare.ruleChoices.isEmpty && bare.wish == "delete bot: @poet")
        let new = req("a", ["summary": "run a command on the server", "preview": "ls", "expiresAt": "2026-12-20T10:30:00Z",
                            "because": ["kind": "preset", "text": "Careful asks.", "preset": "careful"],
                            "warnings": [["kind": "irreversible", "text": "Can't be undone"], ["kind": "from-the-future", "text": "Hm"]],
                            "ruleChoices": [["id": "exact", "title": "Only this command", "match": ["kind": "execute", "pattern": "ls", "exact": true]]]])
        #expect(new.warnings.map(\.kind) == [.irreversible, .other])
        #expect(new.ruleChoices.first?.match.exact == true && new.because?.kind == .preset && new.expiresAt != nil)
        // The command stays visible even when the sentence holds its letters.
        #expect(new.extraPreview == "ls")
        #expect(req("a", ["kind": "edit", "summary": "change the file ~/a.md", "preview": "/srv/bots/ada/home/a.md"]).extraPreview == nil)
    }

    @Test func emailRoundTrip() throws {
        let a = req("m", ["editable": "email", "input": ["from": "bot@x.org", "to": ["a@x.org"], "subject": "Hi", "text": "Hello"]])
        #expect(a.editableEmail == EmailEdit(to: ["a@x.org"], subject: "Hi", text: "Hello"))
        #expect(req("m", ["input": ["to": ["a@x.org"]]]).editableEmail == nil)
        #expect(EmailEdit.addresses("a@x.org, Bea <b@x.org>;\n c@x.org,") == ["a@x.org", "Bea <b@x.org>", "c@x.org"])
        // Nothing extra goes out for a plain decision.
        let plain = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(ApprovalDecisionRequest(.deny, answer: "no"))) as? [String: String]
        #expect(plain == ["decision": "deny", "note": "no"])
    }

    @Test func answersOfAQuestionCard() {
        let options = [["id": "a", "name": "A", "kind": "answer"], ["id": "b", "name": "B", "kind": "answer"]]
        let plain = req("p", ["kind": "question", "options": options])
        #expect(plain.answerBody(chosen: ["": ["b"]], texts: ["": " because "], files: []) == ApprovalDecisionRequest(decision: "b", note: "because"))
        #expect(plain.answerBody(chosen: [:], texts: ["": "neither"], files: []) == ApprovalDecisionRequest(decision: "allow_once", note: "neither"))

        let card = req("c", ["kind": "question", "questions": [["id": "q1", "text": "Which?", "options": options, "multiple": true],
                                                               ["id": "q2", "text": "When?"], ["id": "q3", "text": "Why?"]]])
        // The order of the options, not of the clicks; what has no answer is left out.
        let file = AttachmentRef(id: "f", name: "a.txt", mimeType: "text/plain", size: 1, url: "/f")
        let body = card.answerBody(chosen: ["q1": ["b", "a"], "q3": []], texts: ["q2": "Friday", "q3": "  "], files: [file])
        #expect(body.answers == [QuestionAnswer(questionId: "q1", optionIds: ["a", "b"]), QuestionAnswer(questionId: "q2", text: "Friday")])
        #expect(body.decision == "allow_once" && body.note == nil && body.attachments == [file])
    }

    @Test func emailWithFilesAndBcc() throws {
        let r = req("m", ["editable": "email", "input": ["from": "a@x.org", "to": ["b@x.org"], "bcc": ["c@x.org"], "subject": "Hi", "text": "Hello",
                                                         "files": [["id": "f1", "name": "a.pdf", "mimeType": "application/pdf", "size": 2048, "url": "/api/uploads/f1", "sha256": "00"]]]])
        #expect(r.emailFiles == [AttachmentRef(id: "f1", name: "a.pdf", mimeType: "application/pdf", size: 2048, url: "/api/uploads/f1")])
        var mail = try #require(r.editableEmail)
        #expect(mail.bcc == ["c@x.org"] && mail.files == ["f1"])
        mail.files = []
        // The server reads "files" as those to keep: none must be said, too.
        let sent = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(mail)) as? [String: Any]
        #expect(sent?["files"] as? [String] == [] && sent?["bcc"] as? [String] == ["c@x.org"])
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
        let a = req("s", ["kind": "secret_request", "reason": "To read issues", "secretRequest": ["name": "GH_TOKEN"]])
        let alert = posts(p.handle(.approvalRequested(a), ctx())).first
        #expect(alert?.title == "Pip needs a secret" && alert?.body == "GH_TOKEN\nTo read issues" && alert?.approvalId == nil)
        let risky = req("r", ["summary": "run a command on the server", "preview": "rm -rf x", "warnings": [["kind": "irreversible", "text": "Can't be undone"]]])
        #expect(posts(p.handle(.approvalRequested(risky), ctx())).first?.body == "Can't be undone. Run a command on the server\nrm -rf x")
    }
}

@Suite("Rules that end")
struct RuleEndTests {
    func rule(_ more: [String: Any] = [:]) -> ApprovalRule {
        var j: [String: Any] = ["id": "r", "match": ["kind": "execute"], "action": "allow", "description": "x", "createdAt": "2026-07-01T10:00:00Z", "hits": 0]
        j.merge(more) { $1 }
        return try! AcornJSON.decoder.decode(ApprovalRule.self, from: JSONSerialization.data(withJSONObject: j))
    }

    @Test func words() {
        let now = RFC3339.parse("2026-07-01T10:00:00Z")!
        func text(_ r: ApprovalRule, _ now: Date = now) -> String? { r.endText(now: now, locale: Locale(identifier: "en_GB"), timeZone: .gmt) }
        #expect(text(rule()) == nil && !rule().hasEnded())
        let hour = rule(["ends": ["from": "2026-07-01T10:00:00Z", "at": "2026-07-01T11:00:00Z"]])
        #expect(text(hour) == "Ends 11:00" && text(hour, now + 3600) == "Ended")
        // Midnight is still today.
        #expect(["Ends 0:00", "Ends 00:00"].contains(text(rule(["ends": ["at": "2026-07-02T00:00:00Z"]]))))
        #expect(text(rule(["ends": ["at": "2026-07-03T09:00:00Z"]])) == "Ends Fri 09:00")
        #expect(text(rule(["ends": ["taskId": "t"]])) == "Until its task ends" && text(rule(["ends": ["turnId": "t"]])) == "Until its answer is done")
        let ended = rule(["ends": ["taskId": "t"], "endedAt": "2026-07-01T09:00:00Z"])
        #expect(text(ended) == "Ended" && [ended, hour].endedLast(now: now) == [hour, ended])
    }

    @Test func previewWords() throws {
        func preview(_ j: String) throws -> RulePreview { try AcornJSON.decoder.decode(RulePreview.self, from: Data(j.utf8)) }
        let p = try preview(#"{"days":30,"matched":2,"unclear":1,"unlisted":true,"requests":[{"id":"a","at":"2026-07-01T10:00:00Z","botId":"b","kind":"execute","title":"t","summary":"s","preview":"\n git push\nmore","state":"allowed","asked":true},{"id":"c","at":"2026-07-01T10:00:00Z","kind":"mcp","summary":"Create an issue","state":"new state"}]}"#)
        #expect(p.headline == "Would have matched 2 requests in the last 30 days" && p.gaps?.hasPrefix("1 long request was") == true)
        #expect(p.requests[0].what == "git push" && p.requests[0].isCommand && p.requests[0].outcome == "Asked you · allowed")
        #expect(p.requests[1].what == "Create an issue" && p.requests[1].outcome.hasPrefix("Did not ask"))
        #expect(try preview(#"{"days":30}"#).gaps == nil && preview(#"{"days":30}"#).headline.contains("nothing"))
    }

    @Test func aRuleWithoutAnEndSendsNone() throws {
        let scope = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(RuleScope(choice: "exact"))) as? [String: Any]
        #expect(scope?.keys.sorted() == ["allBots", "choice"])
    }
}
