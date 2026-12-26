import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

/// Requests that go on to somebody else's server, or take long on this one.
@Suite("Requests that take long")
struct SlowAnswerTests {
    private func client(_ server: ScriptedServer) -> APIClient { APIClient(baseURL: URL(string: "http://box:7777")!, token: "t", transport: server) }

    /// The server gives the other place a minute. Its reason is better than
    /// "The server took too long to answer".
    @Test func theAppWaitsLongerThanTheServerDoes() async throws {
        let server = ScriptedServer(), api = client(server)
        _ = try? await api.offsiteCopies()
        _ = try? await api.testOffsite()
        _ = try? await api.addCalendarAccount(CalendarAccountInput())
        _ = try? await api.checkCalendarAccount("c")
        #expect(server.requests.count == 4 && server.requests.allSatisfy { $0.timeoutInterval > 60 })
        // The time limit of the mail routes on the server is 90 seconds.
        _ = try? await api.addMailAccount(MailAccountInput())
        _ = try? await api.checkMailAccount("m")
        #expect(server.requests.suffix(2).allSatisfy { $0.timeoutInterval > 90 })
        // Two minutes for a messenger, three for the program of a connection.
        _ = try? await api.createChannel(ChannelInput(kind: .slack))
        _ = try? await api.testChannel("c")
        #expect(server.requests.suffix(2).allSatisfy { $0.timeoutInterval > 120 })
        _ = try? await api.testConnection("c")
        #expect(server.requests.count == 9 && server.requests.last.map { $0.timeoutInterval > 180 } == true)
    }

    /// "Save Diagnostics" names what the app could not read, also here.
    @Test func whatCannotBeReadIsNoted() async throws {
        let server = ScriptedServer()
        server.on("POST /api/voice/print", 200, #"{"at":"2026-12-24T08:00:00Z"}"#)
        let e = await #expect(throws: AcornError.self) { try await client(server).teachVoice(Data([1])) }
        #expect(e?.code == "bad_response" && UnreadParts.list.contains("VoicePrint.taught: missing"))
        #expect(server.requests.first?.value(forHTTPHeaderField: "Content-Type") == "audio/wav" && server.bodies == [Data([1])])
    }
}
