import AcornFixtures
import AcornKit
import Foundation

/// The fixtures, but the addresses in `answers` ("GET /api/bots/x") answer what the test says.
nonisolated struct ScriptedTransport: HTTPTransport {
    enum Answer: Sendable {
        case json(Int, String)
        case unreachable
        /// Says nothing until the request is cancelled.
        case silence
    }

    var answers: [String: Answer]

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        switch answers["\(request.httpMethod ?? "GET") \(url.path)"] {
        case nil: return try await FixtureTransport().send(request)
        case .json(let status, let body): return (Data(body.utf8), HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!)
        case .unreachable: throw URLError(.cannotConnectToHost)
        case .silence:
            try await Task.sleep(for: .seconds(600))
            throw URLError(.timedOut)
        }
    }
}
