import Foundation
import Testing
@testable import AcornKit

@Suite("Loopback sign-in receiver")
struct LoopbackReceiverTests {
    /// Does not follow the redirect to the app link, so the test can read it.
    final class NoRedirects: NSObject, URLSessionTaskDelegate {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest) async -> URLRequest? { nil }
    }

    @Test func handsOverTheAnswerAndSendsTheBrowserOn() async throws {
        let got = AsyncStream<[String: String]>.makeStream()
        let receiver = try await LoopbackReceiver.start { answer in
            got.continuation.yield(answer)
            return .redirect(URL(string: "acorn://oauth-done?connection=c1")!)
        }
        defer { receiver.stop() }
        #expect(receiver.redirectURL == "http://127.0.0.1:\(receiver.port)/oauth/callback")

        let session = URLSession(configuration: .ephemeral)
        let (_, response) = try await session.data(from: URL(string: receiver.redirectURL + "?code=c%20d&state=s1&iss=https%3A%2F%2Fauth.example")!, delegate: NoRedirects())
        let http = try #require(response as? HTTPURLResponse)
        #expect(http.statusCode == 302)
        #expect(http.value(forHTTPHeaderField: "Location") == "acorn://oauth-done?connection=c1")
        var answers = got.stream.makeAsyncIterator()
        #expect(await answers.next() == ["code": "c d", "state": "s1", "iss": "https://auth.example"])

        // Microsoft sends the browser to `localhost`, which can mean ::1 first.
        let (_, named) = try await session.data(from: URL(string: "http://localhost:\(receiver.port)/oauth/callback?code=2")!, delegate: NoRedirects())
        #expect((named as? HTTPURLResponse)?.statusCode == 302)
        #expect(await answers.next() == ["code": "2"])

        // Any other path is not answered with the handler.
        let (_, other) = try await session.data(from: URL(string: "http://127.0.0.1:\(receiver.port)/favicon.ico")!)
        #expect((other as? HTTPURLResponse)?.statusCode == 404)
    }

    @Test func aSecondReceiverTakesAnotherPort() async throws {
        let first = try await LoopbackReceiver.start { _ in .page(title: "a", body: "b") }
        defer { first.stop() }
        let second = try await LoopbackReceiver.start { _ in .page(title: "a", body: "b") }
        defer { second.stop() }
        #expect(first.port != second.port)
        #expect(second.port != 0)
    }

    @Test func requestHeads() {
        #expect(LoopbackReceiver.query(ofRequest: "GET /oauth/callback?error=access_denied&error_description=No+thanks HTTP/1.1\r\nHost: x") == ["error": "access_denied", "error_description": "No+thanks"])
        #expect(LoopbackReceiver.query(ofRequest: "POST /oauth/callback?code=1 HTTP/1.1") == nil)
        #expect(LoopbackReceiver.query(ofRequest: "GET /other?code=1 HTTP/1.1") == nil)
    }
}
