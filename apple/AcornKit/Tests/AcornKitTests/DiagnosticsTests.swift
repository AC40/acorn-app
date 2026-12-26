import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Diagnostics")
struct DiagnosticsTests {
    private let app = FeedbackReport.About(version: "0.4.0 (530)", system: "macOS 26.1", device: "Mac", server: "0.4.0")
    /// The whole text, when the server is made to answer the one question as told.
    private func text(_ answer: (ScriptedServer, String) -> Void) async -> String {
        let server = ScriptedServer()
        answer(server, "GET /api/diagnostics")
        return Diagnostics.text(app: app, server: await APIClient(baseURL: Fixtures.serverURL, token: "t", transport: server).diagnostics(), unread: [])
    }

    @Test func thePartOfTheAppStandsFirst() async {
        #expect(await text { $0.on($1, 200, #"{"text":"Server\n  Acorn 0.4.0\n"}"#) } == "App\n  Acorn 0.4.0 (530), macOS 26.1, Mac, server 0.4.0\n  the server answers\n\nServer\n  Acorn 0.4.0\n")
    }

    /// A server that is broken is the reason for the report: the app still writes its part.
    @Test func aServerWithoutAnAnswerIsTold() async {
        #expect(await text { $0.on($1, 404, "") }.hasSuffix("sent no diagnostics (not_found)\n"))
        #expect(await text { $0.on($1, 503, "") }.hasSuffix("sent no diagnostics (unavailable)\n"))
        let away = await text { $0.on($1, fails: .cannotConnectToHost) }
        #expect(away.contains("sent no diagnostics (") && !away.contains(Fixtures.serverURL.host()!))
    }

    @Test func namesWhatTheAppCouldNotRead() {
        #expect(Diagnostics.text(app: app, server: .text("Server\n"), unread: ["Bot.status: unknown word"])
            == "App\n  Acorn 0.4.0 (530), macOS 26.1, Mac, server 0.4.0\n  the server answers\n  not understood: Bot.status: unknown word\n\nServer\n")
    }

    @Test func theLogLevelIsReadAndSet() async throws {
        let server = ScriptedServer(), api = APIClient(baseURL: Fixtures.serverURL, token: "t", transport: server)
        server.on("GET /api/log", 200, #"{"detailed":false}"#)
        server.on("PATCH /api/log", 200, #"{"detailed":true}"#)
        #expect(try await !api.detailedLog())
        #expect(try await api.setDetailedLog(true))
        #expect(server.bodies.map { String(decoding: $0, as: UTF8.self) } == [#"{"detailed":true}"#])
    }
}
