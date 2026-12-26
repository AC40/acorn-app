import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

@Suite("The form of a mail account")
@MainActor
struct MailAccountFormTests {
    func account() throws -> MailAccount { try AcornJSON.decoder.decode(MailAccount.self, from: Data(MailAccountTests.account.utf8)) }

    func lookup(_ more: String = "") throws -> MailLookup {
        try AcornJSON.decoder.decode(MailLookup.self, from: Data(#"{"address":"anna@example.com","provider":"Example","found":true,"imap":{"host":"imap.example.com","port":993,"security":"tls"}\#(more)}"#.utf8))
    }

    @Test func onlyWhatChangedIsSent() throws {
        let a = try account()
        var form = MailAccountForm(a)
        #expect(try form.changes(from: a) == MailAccountInput())
        form.password = "  "
        form.imap.port = "1993"
        #expect(try form.changes(from: a) == MailAccountInput(imap: MailServer(host: "imap.example.com", port: 1993, security: .tls)))
        form.password = "new one"
        form.imap.port = "993"
        form.name = " "
        #expect(try form.changes(from: a) == MailAccountInput(name: "", password: "new one"))
    }

    /// The usual port goes with the encryption; a port of the user's own stays.
    @Test func thePortGoesWithTheEncryption() throws {
        var form = try MailAccountForm(account())
        form.imap.choose(.starttls)
        #expect(form.imap.port == "143")
        form.smtp.port = "2525"
        form.smtp.choose(.tls)
        #expect(form.smtp.port == "2525")
        form.smtp.port = ""
        #expect(try form.changes(from: account()).smtp == MailServer(host: "smtp.example.com", port: 465, security: .tls))
    }

    @Test(arguments: ["99x", "0", "70000", "-1"])
    func aWrongPortIsAnError(_ port: String) throws {
        var form = try MailAccountForm(account())
        form.imap.port = port
        #expect(throws: AcornError.self) { try form.changes(from: account()) }
        #expect(throws: AcornError.self) { try form.input(lookup: lookup(), botIds: []) }
    }

    @Test func anEmptiedServerIsAnError() throws {
        var form = try MailAccountForm(account())
        form.smtp.host = " "
        #expect(throws: AcornError.self) { try form.changes(from: account()) }
        // Nobody asks for the server of an account that does not send.
        form.sends = false
        #expect(try form.changes(from: account()) == MailAccountInput(sending: .off))
    }

    @Test func aNewAccountLeavesTheRestToTheServer() throws {
        var form = MailAccountForm()
        (form.address, form.password) = (" anna@example.com ", "secret")
        #expect(try form.input(lookup: lookup(), botIds: ["b"]) == MailAccountInput(address: "anna@example.com", password: "secret", botIds: ["b"]))
        // Only another port: for the server that was found.
        form.imap.port = "1993"
        form.sends = false
        form.smtp.port = "wrong"
        #expect(try form.input(lookup: lookup(), botIds: []) == MailAccountInput(address: "anna@example.com", password: "secret", imap: MailServer(host: "imap.example.com", port: 1993, security: .tls), sending: .off, botIds: []))
        #expect(try form.input(lookup: lookup(#","auth":"microsoft""#), botIds: []).password == nil)
    }

    @Test func whatIsAnAddress() {
        func isOne(_ s: String) -> Bool { var f = MailAccountForm(); f.address = s; return f.hasAddress }
        #expect(isOne(" anna@example.com "))
        for s in ["", "anna", "anna@", "@example.com", "anna@example", "anna@example.", "a@b@example.com"] { #expect(!isOne(s), "\(s)") }
    }

    /// An address the server could not look up can be tried again, and the
    /// answer for the address before it is gone.
    @Test func aLookupThatFailedCanBeTriedAgain() async throws {
        let server = FaultTests.Server { _, _, n in n == 2 ? nil : #"{"address":"\#(n)@example.com","provider":"Example","found":true}"# }
        let api = APIClient(baseURL: Fixtures.serverURL, token: "t", transport: server), lookup = MailAddressLookup()
        await lookup.look("1@example.com", api: api)
        #expect(lookup.answer?.address == "1@example.com")
        await lookup.look("3@example.com", api: api)
        #expect(lookup.found == nil)
        guard case .failed = lookup.state else { Issue.record("no error"); return }
        await lookup.look("3@example.com", api: api)
        #expect(lookup.answer?.address == "3@example.com")
        lookup.clear()
        #expect(lookup.found == nil)
    }
}
