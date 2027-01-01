import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Setup of a server")
struct OnboardingTests {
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
        #expect(draft.name == b.name && draft.role == b.role && draft.instructions == b.instructions && draft.avatar == b.avatar)
        draft.role = "My own"
        draft.avatar.shape = "bear"
        let mine = draft.avatar
        draft.apply(a)
        #expect(draft.role == "My own" && draft.avatar == mine)
        #expect(draft.name == a.name && draft.instructions == a.instructions && draft.template == a && draft.isReady)
    }
}

#if os(macOS)
import AppKit
import SwiftUI

extension OnboardingTests {
    private static func ownGateway(models count: Int) throws -> BrainCatalog {
        let models = (1...count).map { #"{"id":"gw/model-\#($0)","name":"Stand-in \#(String(format: "%02d", $0))","options":[]}"# }.joined(separator: ",")
        let json = #"{"agents":[],"providers":[{"id":"custom-1766900000","name":"Own Gateway","kind":"openai_compatible","purpose":"brain","configured":true,"baseUrl":"https://gw.example/v1","keyHint":"sk-…d-in","models":[\#(models)],"lastError":null}],"favorites":[]}"#
        return try JSONDecoder().decode(BrainCatalog.self, from: Data(json.utf8))
    }

    private static func buttons(in views: [NSView], _ fits: (String) -> Bool) -> [VoiceOverNode] {
        func all(_ e: VoiceOverNode, depth: Int) -> [VoiceOverNode] { depth > 80 ? [] : [e] + e.children.flatMap { all($0, depth: depth + 1) } }
        return views.flatMap { all(VoiceOverNode(object: $0), depth: 0) }
            .filter { $0.role == .button && fits([$0.label, $0.title].compactMap(\.self).joined(separator: " ")) }
    }

    @Test func theBrainOfTheFirstBotOpensTheModelsOfAnOwnGateway() async throws {
        let app = await Steady.app(fresh: true)
        let store = try #require(app.store)
        store.brains = try Self.ownGateway(models: 83)
        app.isOnboarding = true
        app.onboarding.step = .bot
        let first = try #require(store.readyBrains.first)
        app.onboarding.brain = first
        #expect(first.model == "gw/model-1" && store.models(for: first).count == 83)
        VoiceOverTree.wake()
        let window = Steady.window(FirstBotStep().environment(app), size: CGSize(width: 760, height: 600), dark: false)
        UnopenedPopovers.insteadOfPopovers()
        window.orderUnseen()
        let step = try #require(window.contentView)
        defer {
            UnopenedPopovers.forget()
            window.contentView = nil
            window.close()
        }
        try await until("the step is drawn") { !Self.buttons(in: [step]) { $0.contains("Back") }.isEmpty }
        let chip = try #require(Self.buttons(in: [step]) { $0.contains("Stand-in 01") }.first, "The brain of the first bot looks like a choice, and is no button")
        #expect(chip.press())
        #expect(!NSApp.windows.contains { $0.isVisible && String(describing: type(of: $0)).contains("Popover") })
        try await until("the models of the gateway open") { !Self.buttons(in: UnopenedPopovers.views) { $0.hasPrefix("Stand-in 05") }.isEmpty }
        #expect(Self.buttons(in: UnopenedPopovers.views) { $0.hasPrefix("Stand-in 05") }.first?.press() == true)
        try await until("the first bot thinks with the chosen model") { app.onboarding.brain?.model == "gw/model-5" }
    }
}
#endif
