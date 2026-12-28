import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Requests that take long")
struct SlowAnswerTests {
    private func client(_ server: ScriptedServer) -> APIClient { APIClient(baseURL: URL(string: "http://box:7777")!, token: "t", transport: server) }

    private static let serverLimits = (calendarOrCopy: 60.0, mail: 90.0, channel: 120.0, connection: 180.0)

    @Test func theAppWaitsLongerThanTheServerDoes() async throws {
        let server = ScriptedServer(), api = client(server)
        _ = try? await api.offsiteCopies()
        _ = try? await api.testOffsite()
        _ = try? await api.addCalendarAccount(CalendarAccountInput())
        _ = try? await api.checkCalendarAccount("c")
        #expect(server.requests.count == 4 && server.requests.allSatisfy { $0.timeoutInterval > Self.serverLimits.calendarOrCopy })
        _ = try? await api.addMailAccount(MailAccountInput())
        _ = try? await api.checkMailAccount("m")
        #expect(server.requests.suffix(2).allSatisfy { $0.timeoutInterval > Self.serverLimits.mail })
        _ = try? await api.createChannel(ChannelInput(kind: .slack))
        _ = try? await api.testChannel("c")
        #expect(server.requests.suffix(2).allSatisfy { $0.timeoutInterval > Self.serverLimits.channel })
        _ = try? await api.testConnection("c")
        #expect(server.requests.count == 9 && server.requests.last.map { $0.timeoutInterval > Self.serverLimits.connection } == true)
        _ = try? await api.teachVoice(Data([1]))
        let serverTakes = try #require(ContractTests.file("shared-rules")["teachVoiceSeconds"]?.doubleValue)
        #expect(server.requests.count == 10 && server.requests.last.map { $0.timeoutInterval > serverTakes } == true)
    }

    @Test func whatCannotBeReadIsNoted() async throws {
        let server = ScriptedServer()
        server.on("POST /api/voice/print", 200, #"{"at":"2026-12-24T08:00:00Z"}"#)
        let e = await #expect(throws: AcornError.self) { try await client(server).teachVoice(Data([1])) }
        #expect(e?.code == "bad_response" && UnreadParts.list.contains("VoicePrint.taught: missing"))
        #expect(server.requests.first?.value(forHTTPHeaderField: "Content-Type") == "audio/wav" && server.bodies == [Data([1])])
    }
}
