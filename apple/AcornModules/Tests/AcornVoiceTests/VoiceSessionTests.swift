import AcornSpeech
import Foundation
import Testing
@testable import AcornVoice

@Suite("Starting and ending a call")
@MainActor
struct VoiceSessionTests {
    private struct Refused: Error {}

    private func session(_ permission: SpeechStandIn.Permission = .granted, join: @escaping @Sendable () async throws -> VoiceConnection.Join) -> VoiceSession {
        var state = SpeechStandIn()
        state.permission = permission
        return VoiceSession(connection: VoiceConnection(join: join, transcribe: { _ in "" }),
                            devices: AudioDevices(hardware: StandInHardware(state), defaults: UserDefaults(suiteName: "acorn-voice-\(UUID())")!))
    }

    @Test func aRefusedMicrophoneIsSaid() async {
        let s = session(.denied) { throw Refused() }
        await s.start()
        #expect(s.state == .idle && s.error == .microphoneDenied)
    }

    /// The answer of the server for an ended call comes while the next one starts.
    @Test func aCallThatWasEndedDoesNotTouchTheNextOne() async throws {
        let (answers, answer) = AsyncStream<Void>.makeStream()
        let s = session {
            for await _ in answers { break }
            throw Refused()
        }
        let first = Task { await s.start() }
        try await until { s.statusDetail == "Connecting…" }
        s.stop()
        let second = Task { await s.start() }
        try await until { s.statusDetail == "Connecting…" }
        answer.yield()
        await first.value
        #expect(s.state == .preparing && s.error == nil)
        s.stop()
        answer.finish()
        await second.value
        #expect(s.state == .idle && s.error == nil)
    }

    @Test func aMemoWithoutACallIsSaid() async {
        let s = session { throw Refused() }
        await s.send(voiceMemo: URL(filePath: "/no/such/file.m4a"))
        #expect(s.memoProblem == "Voice memo: Voice mode isn't connected." && !s.isSendingMemo)
    }

    private func until(_ done: () -> Bool) async throws {
        let end = ContinuousClock.now + .seconds(30)
        while !done() {
            try #require(ContinuousClock.now < end)
            try await Task.sleep(for: .milliseconds(5))
        }
    }
}
