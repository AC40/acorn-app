#if os(macOS)
import AcornFixtures
@testable import AcornKit
import AppKit
import Network
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Errors beside the banner over a lost connection", .serialized, .timeLimit(.minutes(2)))
struct ErrorsBesideBannerTests {
    @MainActor final class SilentServer {
        private let listener: NWListener
        private var open: [NWConnection] = []
        private var asked = 0

        init(refuses refused: Int) async throws {
            let local = NWParameters.tcp
            local.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
            listener = try NWListener(using: local)
            listener.newConnectionHandler = { [weak self] connection in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.asked += 1
                    connection.start(queue: .main)
                    self.open.append(connection)
                    if self.asked <= refused {
                        connection.receive(minimumIncompleteLength: 1, maximumLength: 65536) { _, _, _, _ in
                            connection.send(content: Data("HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".utf8), completion: .idempotent)
                        }
                    }
                }
            }
            listener.start(queue: .main)
            try await until("the silent server listens") { (listener.port?.rawValue ?? 0) != 0 }
        }

        var url: URL { URL(string: "http://127.0.0.1:\(listener.port!.rawValue)")! }

        func hangUp() {
            listener.cancel()
            open.forEach { $0.forceCancel() }
            open = []
        }
    }

    @MainActor final class Screen {
        let server = ScriptedServer(otherwise: FixtureTransport())
        let store: AcornStore
        private let window: NSWindow

        static let nobodyAnswers = URL(string: "http://127.0.0.1:1")!

        init(at url: URL = nobodyAnswers, @ViewBuilder _ view: () -> some View) {
            store = AcornStore(account: ServerAccount(serverURL: url, token: "t", deviceId: "d", serverName: "Oak"), transport: server)
            store.streamBackoff = Backoff(base: 0.05, cap: 3600)
            VoiceOverTree.wake()
            window = Steady.window(view().environment(AppModel(store: store)).environment(store), size: CGSize(width: 800, height: 500), dark: false)
        }

        func close() {
            store.stop()
            window.contentView = nil
        }

        private func element(_ label: String) -> SpokenElement? {
            VoiceOverTree.elements(of: window).first { $0.label.contains(label) || $0.value.contains(label) }
        }
        var banner: SpokenElement? { element("Reconnecting") }
        var toast: SpokenElement? { element("Dismiss") }
        func says(_ words: String) -> Bool { element(words) != nil }

        func loseTheConnection() async throws {
            store.start()
            try await until("the banner shows") { banner != nil }
        }

        func loadWithoutServer() async {
            server.offline = true
            await store.refreshTasks()
        }

        func settle() async throws { try await Task.sleep(for: .seconds(1)) }
    }

    private let refused = AcornError(code: "no_shape", message: "The brain drew nothing that looks right.", status: 502)
    private let away = AcornError.network(URLError(.cannotConnectToHost))

    private func page() -> Screen { Screen { MainChrome { Color.clear } } }

    private func expectToastBelowBanner(_ screen: Screen) throws {
        let banner = try #require(screen.banner), toast = try #require(screen.toast)
        #expect(toast.frame.minY >= banner.frame.maxY, "The toast at \(toast.frame) covers the banner at \(banner.frame)")
    }

    @Test func aLoadThatFailsUnderTheBannerSaysNothingMore() async throws {
        let screen = page()
        defer { screen.close() }
        try await screen.loseTheConnection()
        await screen.loadWithoutServer()
        #expect(screen.store.lastError?.isConnectivity == true)
        try await screen.settle()
        #expect(screen.toast == nil && screen.banner != nil)
        try await until("the unsaid error is forgotten") { screen.store.lastError == nil }
    }

    @Test func theSameErrorAgainStaysItsFullTime() async throws {
        let screen = page()
        defer { screen.close() }
        screen.store.report(refused)
        try await until("the error shows") { screen.toast != nil }
        try await Task.sleep(for: .seconds(4))
        screen.store.report(refused)
        let again = ContinuousClock.now
        try await until("the error is gone") { screen.store.lastError == nil }
        #expect(ContinuousClock.now - again > .seconds(5))
    }

    @Test func anotherErrorStandsBelowTheBanner() async throws {
        let screen = page()
        defer { screen.close() }
        try await screen.loseTheConnection()
        screen.store.report(refused)
        await screen.loadWithoutServer()
        try await screen.settle()
        #expect(screen.says(refused.message))
        try expectToastBelowBanner(screen)
    }

    @Test func anActionThatFailsUnderTheBannerIsToldInOtherWords() async throws {
        let screen = page()
        defer { screen.close() }
        try await screen.loseTheConnection()
        screen.store.report(away)
        await screen.loadWithoutServer()
        try await screen.settle()
        #expect(screen.says("Acorn couldn't finish that.") && !screen.says(away.hint!))
        try expectToastBelowBanner(screen)
    }

    @Test func withoutABannerALostConnectionIsStillTold() async throws {
        let main = page()
        defer { main.close() }
        await main.loadWithoutServer()
        try await until("the main window tells it before the banner comes") { main.toast != nil && main.says(away.message) }
        #expect(main.banner == nil)

        let sheet = Screen { Color.clear.modifier(ErrorsOnTop()) }
        defer { sheet.close() }
        sheet.store.start()
        try await until("the connection is lost") { sheet.store.streamState.isOffline }
        await sheet.loadWithoutServer()
        try await until("the sheet tells it") { sheet.toast != nil && sheet.says(away.message) }
    }

    @Test(arguments: [0, 1]) func aLoadThatFailsWhileTheAppStillConnectsIsToldUntilTheBannerComes(failures: Int) async throws {
        let silent = try await SilentServer(refuses: failures)
        defer { silent.hangUp() }
        let screen = Screen(at: silent.url) { MainChrome { Color.clear } }
        defer { screen.close() }
        func connects() -> Bool {
            if case .connecting(failures, _) = screen.store.streamState { true } else { false }
        }
        screen.store.start()
        try await until("the app connects after \(failures) failures") { connects() }

        await screen.loadWithoutServer()
        try await until("the toast tells it") { screen.toast != nil && screen.says(away.message) }
        #expect(connects() && screen.banner == nil && screen.store.lastErrorIsLostLoad)

        silent.hangUp()
        try await until("the banner shows") { screen.banner != nil }
        try await until("the toast makes room") { screen.toast == nil }
        #expect(screen.store.lastError?.isLostConnection == true, "The toast ran out of time and did not make room")
        #expect(screen.banner != nil)
    }

    @Test func aToastThatCameFirstMakesRoomForTheBanner() async throws {
        let screen = page()
        defer { screen.close() }
        await screen.loadWithoutServer()
        try await until("the toast shows") { screen.toast != nil }
        try await screen.loseTheConnection()
        try await screen.settle()
        #expect(screen.toast == nil && screen.banner != nil)

        let other = page()
        defer { other.close() }
        other.store.report(refused)
        try await until("the other toast shows") { other.toast != nil }
        try await other.loseTheConnection()
        try await other.settle()
        try expectToastBelowBanner(other)
    }
}
#endif
