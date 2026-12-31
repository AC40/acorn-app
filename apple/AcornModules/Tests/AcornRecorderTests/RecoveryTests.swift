import AcornWire
import Foundation
import Testing
@testable import AcornRecorder

@MainActor
@Suite(.serialized)
struct RecoveryTests {
    let scratch = Scratch()

    private func recordTwoSeconds() async throws {
        let s = try RecordingSession(id: "r", startedAt: Date(), room: true, store: scratch.store, transcript: nil, onLevels: { _ in }, onProblem: { _ in })
        s.begin(at: 0)
        for i in 0..<20 { s.push(Sound(samples: sine(440, seconds: 0.1), rate: 48000, host: Double(i) / 10), from: .me, now: Double(i + 1) / 10) }
        try await s.end(at: 2, clock: .real)
    }

    @Test func aTestNeverUsesTheRecordingsOfTheUser() throws {
        let own = try #require(UserFolders.ofTest)
        #expect(RecordingStore.standard.directory.path.hasPrefix(own.path + "/"))
    }

    @Test func theSoundIsKeptUntilItsFinishedFileIsWritten() async throws {
        try await recordTwoSeconds()
        let folder = scratch.store.folder("r"), sound = folder.appending(path: "mix.aac").path
        let blocker = folder.appending(path: "mix.m4a.part/x", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: blocker, withIntermediateDirectories: true)
        await #expect(throws: RecorderProblem.self) { try await scratch.store.finish("r") }
        #expect(FileManager.default.fileExists(atPath: sound))
        try? FileManager.default.removeItem(at: blocker.deletingLastPathComponent())
        let f = try await scratch.store.finish("r")
        #expect(rms(try read(f.parts[.mix]!.url)) > 0.15)
        #expect(!FileManager.default.fileExists(atPath: sound))
        #expect(try await scratch.store.finish("r").parts == f.parts)
    }

    @Test func anUnreadableSoundFileIsNotReplacedBySilence() async throws {
        try await recordTwoSeconds()
        let sound = scratch.store.folder("r").appending(path: "mix.aac").path
        try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: sound)
        await #expect(throws: RecorderProblem.self) { try await scratch.store.finish("r") }
        #expect(FileManager.default.fileExists(atPath: sound))
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: sound)
        let f = try await scratch.store.finish("r")
        #expect(rms(try read(f.parts[.mix]!.url)) > 0.15)
    }

    @Test func aRefusedCallSoundIsOpenedAgain() async throws {
        let others = scratch.url.appending(path: "others.wav")
        try wav(sine(1000, seconds: 60), to: others)
        let h = StandInHardware(.init(others: others.path, speed: 5))
        let r = MeetingRecorder(store: scratch.store, hardware: h, freeBytes: { _ in 10_000_000_000 })
        h.callSoundRefuses = .soundFailed("busy")
        try await r.start(RecordingRequest(id: "a", kind: .call(.everything), liveTranscript: false))
        #expect(r.notices.map(\.kind) == [.soundLost])
        h.sources[1].refuses = nil
        #expect(await until { r.levels.others > 0.3 && r.notices.isEmpty })
        await r.discard()
    }

    @Test func aResumeDuringThePauseCounts() async throws {
        let r = MeetingRecorder(store: scratch.store, hardware: StandInHardware(.init(speed: 5)), freeBytes: { _ in 10_000_000_000 })
        try await r.start(RecordingRequest(id: "p", kind: .room, liveTranscript: false))
        let pause = Task { await r.pause() }, resume = Task { try await r.resume() }
        await pause.value
        try await resume.value
        #expect(r.state == .recording)
        let before = r.elapsed
        #expect(await until { r.elapsed > before + .seconds(1) }, "it says that it records and does not")
        await r.pause()
        #expect(r.state == .paused(.user))
        await r.discard()
        #expect(r.state == .idle)
        await #expect(throws: RecorderProblem.notRecording) { try await r.stop() }
    }

    @Test func anAppWithoutSoundIsWaitedFor() throws {
        #if os(macOS)
        let tap = CallSoundTap(.app("app.acorn.no-such-app"))
        try tap.start(sound: { _ in }, news: { _ in })
        #expect(tap.health.waiting)
        tap.stop()
        #endif
    }

    @Test func aRecordingWithMoreFieldsIsStillRead() throws {
        let f = scratch.store.folder("old")
        try FileManager.default.createDirectory(at: f, withIntermediateDirectories: true)
        try Data(#"{"version":1,"id":"old","startedAt":"2026-12-20T10:00:00Z","parts":["mix"],"priming":2112,"info":{"bot":"b1"},"pauses":[{"atMs":5,"from":"2026-12-20T10:01:00Z","reason":"user"}],"samples":48000,"finished":true}"#.utf8).write(to: f.appending(path: Manifest.name))
        #expect(scratch.store.all().map(\.durationMs) == [1000])
    }
}
