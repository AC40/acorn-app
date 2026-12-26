import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Diagnostics")
struct DiagnosticsTests {
    private struct Canned: HTTPTransport {
        var status = 200
        var body = ""
        var error: URLError?
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            if let error { throw error }
            return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
    }

    private let app = FeedbackReport.About(version: "0.4.0 (530)", system: "macOS 26.1", device: "Mac", server: "0.4.0")
    private func text(_ net: Canned) async -> String {
        Diagnostics.text(app: app, server: await APIClient(baseURL: Fixtures.serverURL, token: "t", transport: net).diagnostics(), unread: [])
    }

    @Test func thePartOfTheAppStandsFirst() async {
        #expect(await text(Canned(body: #"{"text":"Server\n  Acorn 0.4.0\n"}"#)) == "App\n  Acorn 0.4.0 (530), macOS 26.1, Mac, server 0.4.0\n  the server answers\n\nServer\n  Acorn 0.4.0\n")
    }

    /// A server that is broken is the reason for the report: the app still writes its part.
    @Test func aServerWithoutAnAnswerIsTold() async {
        #expect(await text(Canned(status: 404)).hasSuffix("sent no diagnostics (not_found)\n"))
        #expect(await text(Canned(status: 503)).hasSuffix("sent no diagnostics (unavailable)\n"))
        let away = await text(Canned(error: URLError(.cannotConnectToHost)))
        #expect(away.contains("sent no diagnostics (") && !away.contains(Fixtures.serverURL.host()!))
    }

    @Test func namesWhatTheAppCouldNotRead() {
        #expect(Diagnostics.text(app: app, server: .text("Server\n"), unread: ["Bot.status: unknown word"])
            == "App\n  Acorn 0.4.0 (530), macOS 26.1, Mac, server 0.4.0\n  the server answers\n  not understood: Bot.status: unknown word\n\nServer\n")
    }

    @Test func theLogLevelIsRead() async throws {
        let api = APIClient(baseURL: Fixtures.serverURL, token: "t", transport: Canned(body: #"{"detailed":true}"#))
        #expect(try await api.detailedLog())
        #expect(try await api.setDetailedLog(true))
    }
}
