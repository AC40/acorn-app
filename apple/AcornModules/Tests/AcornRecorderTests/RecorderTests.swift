@preconcurrency import AVFoundation
import Foundation
import Testing
@testable import AcornRecorder

@MainActor
@Suite(.serialized)
struct RecorderTests {
    let scratch = Scratch()

    private func files() throws -> (String, String) {
        let a = scratch.url.appending(path: "me.wav"), b = scratch.url.appending(path: "others.wav")
        try wav([Float](repeating: 0, count: 22050) + sine(440, seconds: 60, rate: 44100), rate: 44100, to: a)
        try wav([Float](repeating: 0, count: 48000) + sine(1000, seconds: 60), to: b)
        return (a.path, b.path)
    }

    private func recorder(_ s: RecorderStandIn) -> (MeetingRecorder, StandInHardware) {
        let h = StandInHardware(s)
        return (MeetingRecorder(store: scratch.store, hardware: h, freeBytes: { _ in s.free ?? 10_000_000_000 }), h)
    }

    private func request(_ kind: RecordingRequest.Kind = .call(.everything), _ id: String = "m1") -> RecordingRequest {
        RecordingRequest(id: id, kind: kind, liveTranscript: false)
    }

    private func record(_ r: MeetingRecorder, _ seconds: Double) async {
        #expect(await until { r.elapsed >= .seconds(seconds) })
    }

    private func startsApart(_ h: StandInHardware) throws -> Double {
        try (#require(h.sources[1].began) - #require(h.sources[0].began)) * 48000
    }

    private func silentPlaces(_ x: [Float], from: Int) -> [Int] {
        stride(from: from, to: x.count - 9600, by: 2400).filter { rms(x[$0..<$0 + 2400]) < 0.15 }
    }

    @Test func aCallMakesThreeFilesInStep() async throws {
        let (me, others) = try files()
        let (r, h) = recorder(.init(me: me, others: others, drift: 200, speed: 5))
        #expect(r.state == .idle && r.elapsed == .zero)
        try await r.start(request())
        #expect(r.state == .recording && r.request?.id == "m1")
        #expect(await until { r.levels.me > 0.5 && r.levels.others > 0.5 })
        await #expect(throws: RecorderProblem.busy) { try await r.start(request(.room, "m2")) }
        #expect(r.unfinished().isEmpty)
        await record(r, 4)
        await r.pause()
        let elapsed = r.elapsed / .milliseconds(1)
        let f = try await r.stop()
        #expect(abs(Double(f.durationMs) - elapsed) <= 1 && r.state == .idle)
        #expect(Set(f.parts.keys) == [.mix, .me, .others])
        #expect(h.sources.allSatisfy { $0.news == nil })
        let a = try read(f.parts[.me]!.url), b = try read(f.parts[.others]!.url), m = try read(f.parts[.mix]!.url)
        #expect(a.count == b.count && b.count == m.count && abs(a.count - f.durationMs * 48) <= 48)
        let x = try #require(a.firstIndex { abs($0) > 0.05 }), y = try #require(b.firstIndex { abs($0) > 0.05 })
        #expect(try abs(Double(y - x - 24000) - startsApart(h)) < 480)
        #expect(abs(pitch(a[96000..<144_000]) - 440) < 3 && abs(pitch(b[96000..<144_000]) - 1000) < 3)
        #expect(abs(rms(m[96000..<144_000]) - 0.3) < 0.02)
        #expect(r.unfinished().map(\.isFinished) == [true])
        #expect(try await r.finish("m1") == f)
        r.remove("m1")
        #expect(r.unfinished().isEmpty)
    }

    @Test func soundThatTheStandInDeliversLateIsNotCutOut() async throws {
        let (me, others) = try files()
        let (r, h) = recorder(.init(me: me, others: others, speed: 5))
        try await r.start(request())
        await record(r, 2)
        for s in h.sources { s.deliversLate(byRealSeconds: 0.6) }
        await record(r, 5)
        h.sources[0].deliversLate(byRealSeconds: 0.6)
        await record(r, 8)
        await r.pause()
        let f = try await r.stop()
        let a = try read(f.parts[.me]!.url), b = try read(f.parts[.others]!.url)
        let x = try #require(a.firstIndex { abs($0) > 0.05 }), y = try #require(b.firstIndex { abs($0) > 0.05 })
        #expect(a.count >= 8 * 48000 - 48 && a.count == b.count)
        #expect(silentPlaces(a, from: x).isEmpty && silentPlaces(b, from: y).isEmpty)
        #expect(try abs(Double(y - x - 24000) - startsApart(h)) < 480)
    }

    @Test func aPauseIsLeftOut() async throws {
        let (me, others) = try files()
        let (r, h) = recorder(.init(me: me, others: others, speed: 5))
        try await r.start(request())
        await record(r, 3)
        await r.pause()
        #expect(r.state == .paused(.user) && r.levels == RecorderLevels())
        let e = r.elapsed
        let later = h.clock.now() + 3
        #expect(await until { h.clock.now() > later })
        #expect(r.elapsed == e)
        try await r.resume()
        #expect(r.state == .recording)
        await record(r, e / .seconds(1) + 3)
        await r.pause()
        let recorded = r.elapsed / .milliseconds(1)
        let f = try await r.stop()
        #expect(abs(Double(f.durationMs) - recorded) <= 1)
        let b = try read(f.parts[.others]!.url), at = Int(e / .milliseconds(1)) * 48
        #expect(rms(b[(at + 12000)..<(at + 36000)]) > 0.2)
        try await r.start(request(.call(.everything), "m2"))
        await record(r, 1)
        await r.pause()
        #expect(try await r.stop().durationMs >= 1000)
    }

    @Test func aRoomHasOneFile() async throws {
        let (me, _) = try files()
        let (r, h) = recorder(.init(me: me, speed: 5))
        try await r.start(request(.room))
        await record(r, 2)
        let f = try await r.stop()
        #expect(Array(f.parts.keys) == [.mix] && h.sources.count == 1)
        #expect(rms(try read(f.parts[.mix]!.url).suffix(24000)) > 0.15)
    }

    @Test func aPhoneCallPausesAndItGoesOnByItself() async throws {
        let (me, _) = try files()
        let (r, h) = recorder(.init(me: me, speed: 2))
        try await r.start(request(.room))
        h.sources[0].say(.interrupted)
        #expect(await until { r.state == .paused(.interrupted) } && r.notices.map(\.kind) == [.interrupted])
        h.sources[0].refuses = .microphoneFailed("busy")
        h.sources[0].say(.interruptionOver)
        #expect(await until { h.sources[0].refusals == 1 })
        #expect(r.state == .paused(.interrupted))
        h.sources[0].refuses = nil
        h.sources[0].say(.interruptionOver)
        #expect(await until { r.state == .recording } && r.notices.isEmpty)
        _ = try await r.stop()
    }

    @Test func aResumeThatFailsIsSaid() async throws {
        let (me, _) = try files()
        let (r, h) = recorder(.init(me: me, speed: 5))
        try await r.start(request(.room))
        await r.pause()
        h.sources[0].refuses = .microphoneFailed("busy")
        await #expect(throws: RecorderProblem.microphoneFailed("busy")) { try await r.resume() }
        #expect(r.state == .paused(.user))
        #expect(r.notices.map(\.text) == ["The microphone could not start."] && r.notices[0].hint == "busy")
        h.sources[0].refuses = nil
        try await r.resume()
        #expect(await until { r.state == .recording && r.notices.isEmpty })
        await r.discard()
    }

    @Test func sleepIsAPause() async throws {
        let (me, others) = try files()
        let (r, _) = recorder(.init(me: me, others: others, speed: 2))
        try await r.start(request())
        await r.sleep()
        #expect(r.state == .paused(.sleep))
        r.woke()
        #expect(await until { r.state == .recording })
        _ = try await r.stop()
    }

    @Test func aDeviceThatHangsIsOpenedAgain() async throws {
        let (me, others) = try files()
        let (r, h) = recorder(.init(me: me, others: others, speed: 5))
        try await r.start(request())
        #expect(await until { r.levels.others > 0.3 })
        let call = h.sources[1], starts = h.sources.map(\.starts)
        call.hangs = true
        try call.restart()
        call.hangs = false
        #expect(await until { call.starts > starts[1] })
        #expect(h.sources[0].starts == starts[0])
        await record(r, r.elapsed / .seconds(1) + 2)
        let f = try await r.stop()
        let a = try read(f.parts[.me]!.url), b = try read(f.parts[.others]!.url)
        #expect(a.count == b.count && rms(b.suffix(24000)) > 0.2)
    }

    @Test func theUserIsTold() async throws {
        let (me, others) = try files()
        let (r, h) = recorder(.init(me: me, others: others, speed: 2))
        let events = r.events()
        try await r.start(request())
        h.sources[0].say(.device("AirPods"))
        #expect(await until { r.notices.map(\.text) == ["Acorn records with AirPods now."] })
        h.sources[0].say(.lost)
        h.sources[1].say(.appQuit)
        #expect(await until { r.notices.contains { $0.kind == .callAppQuit } })
        #expect(r.notices.allSatisfy { !$0.text.isEmpty })
        h.sources[1].say(.appBack)
        #expect(await until { !r.notices.contains { $0.kind == .callAppQuit } })
        await r.discard()
        #expect(r.state == .idle && r.unfinished().isEmpty)
        var seen: [RecorderEvent] = []
        for await e in events { seen.append(e); if e == .state(.idle) { break } }
        #expect(seen.contains { if case .notice(let n) = $0 { n.kind == .microphoneLost } else { false } })
        #expect(seen.first == .state(.askingPermission) && seen.contains(.state(.recording)) && seen.contains(.noticeOver(.callAppQuit)))
    }

    @Test func missingPermissions() async throws {
        let (me, others) = try files()
        let (a, h) = recorder(.init(me: me, others: others, permission: .granted, soundPermission: .denied, speed: 5))
        try await a.start(request())
        #expect(a.notices.map(\.kind) == [.soundRefused] && a.notices[0].hint?.contains("System Settings") == true)
        #if os(macOS)
        #expect(a.notices[0].settingsURL != nil)
        #endif
        await record(a, 2)
        let f = try await a.stop()
        #expect(f.parts.count == 3)
        #expect(rms(try read(f.parts[.others]!.url)) == 0)
        try await a.start(request(.call(.everything), "m3"))
        await record(a, 2)
        h.config.soundPermission = .granted
        #expect(await until { a.notices.isEmpty && a.levels.others > 0.3 })
        let late = try await a.stop()
        #expect(rms(try read(late.parts[.others]!.url).suffix(12000)) > 0.1)
        a.remove("m3")
        let (b, _) = recorder(.init(permission: .denied))
        await #expect(throws: RecorderProblem.soundDenied) { try await b.start(request(.call(.everything), "m2")) }
        #expect(b.state == .failed(.soundDenied))
        await #expect(throws: RecorderProblem.microphoneDenied) { try await b.start(request(.room, "m2")) }
        #expect(b.unfinished().count == 1)
    }

    @Test func silenceBecauseOfThePermission() async throws {
        let (me, others) = try files()
        let (r, _) = recorder(.init(me: me, others: others, soundPermission: .unknown, speed: 20, silent: true))
        try await r.start(request())
        #expect(await until { r.notices.contains { $0.kind == .soundSilent } })
        await r.discard()
    }

    @Test func littleSpace() async throws {
        let (r, _) = recorder(.init(free: 100_000_000))
        await #expect(throws: RecorderProblem.diskFull) { try await r.start(request()) }
        #expect(r.unfinished().isEmpty)

        let (me, _) = try files()
        let free = Box<Int64>(1_000_000_000)
        let h = StandInHardware(.init(me: me, speed: 5))
        let q = MeetingRecorder(store: scratch.store, hardware: h, freeBytes: { _ in free.value })
        let events = q.events()
        try await q.start(request(.room))
        await record(q, 1.5)
        free.change { $0 = 300_000_000 }
        #expect(await until { q.notices.map(\.kind) == [.diskLow] })
        free.change { $0 = 100_000_000 }
        #expect(await until { q.state == .idle } && q.notices.contains { $0.kind == .stoppedDiskFull })
        for await e in events { if case .finished(let f) = e { #expect(f.durationMs > 1000); break } }
    }

    @Test func idsCannotLeaveTheFolder() async throws {
        let f = scratch.store.folder("../../etc/x y")
        #expect(f.deletingLastPathComponent().path == scratch.store.directory.path)
        let (me, _) = try files()
        let (r, _) = recorder(.init(me: me, speed: 5))
        try await r.start(request(.room, "same"))
        await record(r, 1)
        _ = try await r.stop()
        await #expect(throws: RecorderProblem.self) { try await r.start(request(.room, "same")) }
        #expect(r.unfinished().map(\.id) == ["same"])
        await #expect(throws: RecorderProblem.missing) { try await r.finish("nothing") }
    }
}

struct StandInClockTests {
    private let real = Box(100.0)

    private func pass(_ seconds: Double) { real.change { $0 += seconds } }

    @Test func itsTimeWaitsForEverySourceThatPlaysAndNeverJumps() {
        let clock = StandInClock(speed: 5, real: HostClock { [real] in real.value })
        pass(1)
        #expect(clock.now() == 105)
        let me = UUID(), others = UUID()
        #expect(clock.waits(for: me) == 105 && clock.waits(for: others) == 105)
        pass(1)
        #expect(clock.now() == 105 + StandInClock.slack)
        clock.delivered(me, upTo: 107)
        pass(1)
        #expect(clock.now() == 105 + StandInClock.slack)
        pass(1)
        clock.delivered(others, upTo: 106)
        #expect(clock.now() == 105 + StandInClock.slack)
        pass(0.0625)
        #expect(clock.now() == 105.3125 + StandInClock.slack)
    }

    @Test func aSourceThatEndedDoesNotHoldIt() {
        let clock = StandInClock(speed: 5, real: HostClock { [real] in real.value })
        let me = UUID(), others = UUID()
        _ = (clock.waits(for: me), clock.waits(for: others))
        clock.delivered(me, upTo: 103)
        pass(1)
        clock.waitsNoLonger(for: others)
        #expect(clock.now() == 100 + StandInClock.slack)
        pass(1)
        #expect(clock.now() == 103 + StandInClock.slack)
        clock.waitsNoLonger(for: me)
        clock.delivered(me, upTo: 103)
        pass(1)
        #expect(clock.now() == 108 + StandInClock.slack)
    }

    @Test func aSourceNeverWaitsForATimeThatTheClockCannotReach() {
        #expect(1 / FileSource.piecesPerSecond < StandInClock.slack && StandInClock.slack < RecordingSession.settling)
        #expect(RecordingSession.settling < Double(RecordingSession.patience) / Track.rate)
    }
}

struct CrashTests {
    let scratch = Scratch()

    private func cutOff(_ id: String, seconds: Int) throws -> URL {
        let s = try RecordingSession(id: id, startedAt: Date(), room: false, store: scratch.store, transcript: nil, onLevels: { _ in }, onProblem: { _ in })
        s.begin(at: 0)
        let a = sine(440, seconds: 0.1), b = sine(1000, seconds: 0.1)
        for i in 0..<seconds * 10 {
            s.push(Sound(samples: a, rate: 48000, host: Double(i) / 10), from: .me, now: Double(i + 1) / 10)
            s.push(Sound(samples: b, rate: 48000, host: Double(i) / 10), from: .others, now: Double(i + 1) / 10)
        }
        _ = s.seconds(now: 1)
        return scratch.store.folder(id)
    }

    @Test func aCutOffRecordingIsFoundAndFinished() async throws {
        let f = try cutOff("cut", seconds: 20)
        let me = f.appending(path: "me.aac"), others = f.appending(path: "others.aac")
        try (Data(contentsOf: me).dropLast(5)).write(to: me)
        let d = try Data(contentsOf: others)
        try d.prefix(d.count / 2).write(to: others)

        let all = scratch.store.all()
        #expect(all.map(\.id) == ["cut"] && !all[0].isFinished && abs(all[0].durationMs - 19000) < 2500)
        let done = try await scratch.store.finish("cut")
        #expect(done.durationMs > 17000 && done.durationMs <= 20000)
        let a = try read(done.parts[.me]!.url), b = try read(done.parts[.others]!.url), m = try read(done.parts[.mix]!.url)
        #expect(a.count == b.count && b.count == m.count)
        #expect(rms(a[..<400_000]) > 0.2 && rms(b[24000..<200_000]) > 0.2 && rms(b.suffix(100_000)) < 0.001)
        #expect(!FileManager.default.fileExists(atPath: me.path))
        #expect(scratch.store.all()[0].isFinished)
    }

    @Test func finishingThatWasCutOffGoesOn() async throws {
        let f = try cutOff("cut", seconds: 5)
        let first = try await scratch.store.finish("cut")
        var m = try #require(Manifest.load(f))
        m.finished = false
        try m.save(in: f)
        #expect(try await scratch.store.finish("cut") == first)
    }

    @Test func nothingRecordedIsSaid() async throws {
        let s = try RecordingSession(id: "e", startedAt: Date(), room: true, store: scratch.store, transcript: nil, onLevels: { _ in }, onProblem: { _ in })
        s.begin(at: 0)
        try await s.end(at: 0, clock: .real)
        await #expect(throws: RecorderProblem.empty) { try await scratch.store.finish("e") }
    }

    #if os(macOS)
    @Test func aFullDiskKeepsWhatWasThere() async throws {
        let image = scratch.url.appending(path: "small.dmg"), mount = scratch.url.appending(path: "disk")
        func run(_ a: [String]) throws -> Int32 {
            let p = Process()
            p.executableURL = URL(filePath: "/usr/bin/hdiutil")
            p.arguments = a
            p.standardOutput = FileHandle.nullDevice
            p.standardError = FileHandle.nullDevice
            try p.run()
            p.waitUntilExit()
            return p.terminationStatus
        }
        #expect(try run(["create", "-size", "3m", "-fs", "HFS+", "-volname", "AcornSmall", image.path]) == 0)
        #expect(try run(["attach", image.path, "-nobrowse", "-noautoopen", "-mountpoint", mount.path]) == 0)
        defer { _ = try? run(["detach", mount.path, "-force"]) }
        let store = RecordingStore(directory: mount.appending(path: "Recordings"))
        let problems = Box<[RecorderProblem]>([])
        let s = try RecordingSession(id: "full", startedAt: Date(), room: false, store: store, transcript: nil, onLevels: { _ in }, onProblem: { p in problems.change { $0.append(p) } })
        s.begin(at: 0)
        var t = 0.0
        while problems.value.isEmpty, t < 600 {
            let n = (0..<4800).map { _ in Float.random(in: -0.3...0.3) }
            s.push(Sound(samples: n, rate: 48000, host: t), from: .me, now: t + 0.1)
            s.push(Sound(samples: n, rate: 48000, host: t), from: .others, now: t + 0.1)
            t += 0.1
            if Int(t * 10) % 20 == 0 { _ = s.seconds(now: t) }
        }
        #expect(problems.value == [.diskFull])
        try? await s.end(at: t, clock: .real)
        await #expect(throws: RecorderProblem.diskFull) { try await store.finish("full") }
        #expect(store.all().map(\.isFinished) == [false])
        let elsewhere = scratch.store
        try FileManager.default.createDirectory(at: elsewhere.directory, withIntermediateDirectories: true)
        try FileManager.default.copyItem(at: store.folder("full"), to: elsewhere.folder("full"))
        let f = try await elsewhere.finish("full")
        #expect(Double(f.durationMs) / 1000 > t - 8)
        let me = try read(f.parts[.me]!.url)
        let mix = try read(f.parts[.mix]!.url)
        #expect(me.count == mix.count && rms(me[..<(me.count / 2)]) > 0.1)
    }
    #endif
}

final class Box<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var v: T
    init(_ v: T) { self.v = v }
    var value: T { lock.withLock { v } }
    func change(_ f: (inout T) -> Void) { lock.withLock { f(&v) } }
}
