import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite struct MailAccountTests {
    static let account = #"{"id":"a","address":"anna@example.com","name":"Home","auth":"password","imap":{"host":"imap.example.com","port":993,"security":"tls"},"smtp":{"host":"smtp.example.com","port":587,"security":"starttls"},"sending":"on","botIds":["b"],"createdAt":"2026-03-04T09:00:00Z","status":{"state":"syncing","done":1200,"total":5000},"mails":1200}"#

    func account(_ json: String) throws -> MailAccount { try AcornJSON.decoder.decode(MailAccount.self, from: Data(json.utf8)) }

    @Test func overviewComesAsAnEvent() throws {
        let json = #"{"type":"mail.updated","data":{"accounts":[\#(Self.account)],"keepDays":90,"keepChoices":[30,90],"microsoft":{"ready":false,"redirect":"http://localhost/oauth/callback"}},"seq":0}"#
        let e = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(json.utf8))
        guard case .mailUpdated(let o) = e.event else { Issue.record("not a mail event"); return }
        #expect(o.accounts[0].title == "Home" && o.account("a")?.smtp.security == .starttls && o.account(nil) == nil)
        #expect(o.microsoft?.ready == false && o.microsoft?.fixed == false && o.keepChoices == [30, 90])
    }

    @Test func aNewerServerDoesNotBreakTheList() throws {
        let a = try account(#"{"id":"a","address":"x@example.com","auth":"new_way","imap":{"host":"h","port":1,"security":"quic"},"smtp":{},"status":{"state":"a_new_word"}}"#)
        #expect(a.auth == .password && a.imap.security == .tls && a.status.state == .connecting && a.botIds.isEmpty && a.title == "x@example.com" && a.sending == .unknown)
    }

    @Test func statesInWords() throws {
        #expect(try account(Self.account).statusLine.hasPrefix("Loading mail… 1"))
        var a = try account(Self.account)
        a.status = MailStatus(state: .ok)
        #expect(a.statusLine == "Connected")
        a.sending = .off
        #expect(a.statusLine == "Connected, for reading only")
        a.sending = .blocked
        #expect(a.statusLine == "Connected, but it cannot send" && !a.readsOnly && !a.needsAdmin)
        a.status = MailStatus(state: .signIn, message: "Ask.", code: "admin_approval")
        #expect(a.needsAdmin)
        a.status = MailStatus(state: .signIn, message: "Gmail does not accept the password any more.")
        #expect(a.statusLine == "Gmail does not accept the password any more.")
        a.status.message = nil
        #expect(a.statusLine == "Sign in again")
    }

    /// PATCH changes only what is there: an empty password must not go along.
    @Test func inputHoldsOnlyWhatChanged() throws {
        let json = String(decoding: try AcornJSON.encoder.encode(MailAccountInput(botIds: ["b"])), as: UTF8.self)
        #expect(json == #"{"botIds":["b"]}"#)
    }

    /// A switch for an account that is gone must not look as if it worked.
    @MainActor
    @Test func anUnknownAccountIsAnError() async {
        let store = Fixtures.store()
        await #expect(throws: AcornError.self) { try await store.setAccess(.mail("gone"), bot: Fixtures.bot("pip"), on: true) }
    }

    @Test func aMailOnACardShowsItsSenderAndNeedsTheScreen() throws {
        let json = #"{"id":"r","botId":"b","threadId":"t","itemId":"i","turnId":"u","title":"Send a mail to berta@example.com","kind":"mail","server":"acorn","tool":"mailbox_send","input":{"from":"anna@example.com","to":["berta@example.com"],"subject":"Hi","text":"Hello"},"preview":"From: anna@example.com","risk":"medium","options":[{"id":"allow_once","name":"Allow once","kind":"allow_once"}],"state":"pending","createdAt":"2026-03-04T09:00:00Z","editable":"email"}"#
        let r = try AcornJSON.decoder.decode(ApprovalRequest.self, from: Data(json.utf8))
        #expect(r.emailFrom == "anna@example.com" && r.editableEmail?.to == ["berta@example.com"])
        #expect(r.sendsText && !r.canStack)
    }

    @Test func channelsOnAMailAccount() throws {
        let info = try AcornJSON.decoder.decode(EmailInfo.self, from: Data(#"{"provider":"account","mailAccountId":"a","accountAddress":"anna@example.com","botAddresses":["bot@example.com"]}"#.utf8))
        #expect(info.onAccount && info.mailAccountId == "a")
        let zoho = try AcornJSON.decoder.decode(EmailInfo.self, from: Data(#"{"provider":"zoho","dataCenter":"eu"}"#.utf8))
        #expect(!zoho.onAccount)
        var input = EmailInput(provider: EmailInput.account)
        input.mailAccountId = "a"
        let json = String(decoding: try AcornJSON.encoder.encode(input), as: UTF8.self)
        #expect(json.contains(#""mailAccountId":"a""#) && !json.contains("clientId"))
    }

    @Test func toolsHavePlainNames() {
        for tool in ["accounts", "search", "read", "attachment", "draft", "send", "reply", "move", "mark"] {
            let name = "mailbox_" + tool
            #expect(!ToolTitle.display(title: name, server: "acorn", tool: name).title.lowercased().contains("mailbox"), "\(name)")
        }
    }
}
