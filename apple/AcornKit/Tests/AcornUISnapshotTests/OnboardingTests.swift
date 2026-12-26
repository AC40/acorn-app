import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Setup of a server")
struct OnboardingTests {
    /// A server that takes each code once, as the real one does.
    nonisolated final class Pairing: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var used = 0
        var bots: (json: String, status: Int) = ("[]", 200)

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            func answer(_ json: String, _ status: Int) -> (Data, HTTPURLResponse) {
                (Data(json.utf8), HTTPURLResponse(url: r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
            }
            switch r.url!.path {
            case "/api/pair":
                let first = lock.withLock { used += 1; return used == 1 }
                try await Task.sleep(for: .milliseconds(30))
                let info = String(decoding: Fixtures.data("info"), as: UTF8.self)
                return first ? answer(#"{"token":"new","device":{"id":"dev_new","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z"},"server":\#(info)}"#, 200)
                    : answer(#"{"error":{"code":"invalid_code","message":"Used already."}}"#, 400)
            case "/api/bots": return answer(bots.json, bots.status)
            default: return try await FixtureTransport().send(r)
            }
        }
    }

    private func setUp(_ server: Pairing) -> (AppModel, OnboardingModel) {
        let app = AppModel(credentials: InMemoryCredentialStore([]), transport: server)
        app.onboarding.step = .connect
        app.onboarding.serverText = "http://\(UUID().uuidString.lowercased()).example:7777"
        app.onboarding.code = "123456"
        return (app, app.onboarding)
    }

    @Test func aSecondReturnDoesNotUseTheCodeAgain() async {
        let (app, model) = setUp(Pairing())
        async let first: Void = model.pair(using: app)
        async let second: Void = model.pair(using: app)
        _ = await (first, second)
        defer { if let a = app.store?.account { try? app.signOut(a) } }
        #expect(model.error == nil && !model.connecting && app.accounts.count == 1)
        #expect(model.step == .brain)
    }

    @Test func aRefusedCodeStaysOnThePageAndSaysWhy() async throws {
        let server = Pairing()
        let (app, model) = setUp(server)
        await model.pair(using: app)
        if let a = app.store?.account { try app.signOut(a) }
        let (again, page) = setUp(server)
        await page.pair(using: again)
        #expect(page.error?.message == "Used already." && page.step == .connect && !page.connecting && page.canPair)
    }

    /// The server has bots that could not be read just now: nobody is asked for a first one.
    @Test func botsThatCannotBeReadAreNotMissing() async {
        let server = Pairing()
        server.bots = (#"{"error":{"code":"internal","message":"No."}}"#, 500)
        let (app, model) = setUp(server)
        await model.pair(using: app)
        defer { if let a = app.store?.account { try? app.signOut(a) } }
        #expect(model.step == .done && model.error == nil)
    }

    @Test func aLinkInTheAddressFillsBothFields() {
        let model = OnboardingModel(), code = "tj2quutiqqy7b5jezwgzg5odt3cs7gjo"
        model.serverText = " acorn://pair?url=https%3A%2F%2Fa.example&code=\(code)\n"
        model.takeLink()
        #expect(model.serverText == "https://a.example" && model.code == code && model.canPair)
        model.code = "12"
        model.takeLink()
        #expect(model.code == "12" && !model.canPair)
    }

    private func template(_ id: String) -> BotTemplate {
        BotTemplate(id: id, name: "Name \(id)", role: "Role \(id)", instructions: "Do \(id)", avatar: Avatar(colors: ["#111111"], seed: 7, shape: id), suggestedRoutines: [])
    }

    @Test func aTemplateKeepsWhatTheUserMade() {
        let a = template("fox"), b = template("owl")
        var draft = BotDraft(avatar: Avatar(colors: ["#222222"], seed: 1, shape: "whale"))
        #expect(!draft.isReady)
        draft.apply(a)
        draft.apply(b)
        // Nothing was typed: the second one replaces the first.
        #expect(draft.name == b.name && draft.role == b.role && draft.instructions == b.instructions && draft.avatar == b.avatar)
        draft.role = "My own"
        draft.avatar.shape = "bear"
        let mine = draft.avatar
        draft.apply(a)
        #expect(draft.role == "My own" && draft.avatar == mine)
        #expect(draft.name == a.name && draft.instructions == a.instructions && draft.template == a && draft.isReady)
    }
}
