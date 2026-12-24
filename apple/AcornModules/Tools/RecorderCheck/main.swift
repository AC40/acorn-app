// Real runs of AcornRecorder without a microphone or a sound:
//
//   swift run -c release RecorderCheck long [hours] [folder]
//       a long call with two clocks that run apart, faster than real time
//   swift run RecorderCheck record <me> <others|-> <folder> [language] [speed] [seconds]
//       records two files as if they were the devices, with the live transcript
//       ("-" for others: a talk in a room). Kill it in the middle, then:
//   swift run RecorderCheck list <folder>
//   swift run RecorderCheck finish <folder> <id>
//   swift run RecorderCheck permissions          (asks nothing)
//   swift run RecorderCheck processes            (which apps use sound)
//   swift run RecorderCheck calls [seconds]      (notices calls)
//   swift run RecorderCheck tap <file>
//       plays the file in a second process and records only that one, muted, so
//       that nobody hears it. Needs the permission for system sound; without it
//       this ends and asks nothing.
//
// Make files with `say -o me.wav --data-format=LEF32@48000 "…"`.
import AcornRecorder
@preconcurrency import AVFoundation
import Foundation

setvbuf(stdout, nil, _IOLBF, 0)
let args = Array(CommandLine.arguments.dropFirst())
func out(_ s: String) { print(s) }
func arg(_ i: Int) -> String? { args.count > i && args[i] != "-" ? args[i] : nil }

func megabytes() -> Int {
    var info = task_vm_info_data_t()
    var n = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<natural_t>.size)
    let ok = withUnsafeMutablePointer(to: &info) { p in p.withMemoryRebound(to: integer_t.self, capacity: Int(n)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &n) } }
    return ok == KERN_SUCCESS ? Int(info.phys_footprint) / 1_000_000 : 0
}

func show(_ f: FinishedRecording) {
    out("FINISHED \(f.id): \(Double(f.durationMs) / 1000) s, \(f.pauses.count) pauses, \(f.segments.count) lines")
    for (p, file) in f.parts.sorted(by: { $0.key.rawValue < $1.key.rawValue }) {
        let a = try? AVAudioFile(forReading: file.url)
        out("  \(p.rawValue): \(file.bytes) bytes, \(a.map { Double($0.length) / $0.processingFormat.sampleRate } ?? -1) s  \(file.url.path)")
    }
}

/// Where the clicks are, in seconds, near the given places.
func clicks(_ url: URL, near: [Double]) throws -> [Double?] {
    let f = try AVAudioFile(forReading: url)
    return try near.map { t in
        let from = max(0, AVAudioFramePosition((t - 0.2) * 48000))
        f.framePosition = from
        let b = AVAudioPCMBuffer(pcmFormat: f.processingFormat, frameCapacity: 19200)!
        try f.read(into: b, frameCount: 19200)
        let x = UnsafeBufferPointer(start: b.floatChannelData![0], count: Int(b.frameLength))
        guard let top = x.indices.max(by: { abs(x[$0]) < abs(x[$1]) }), abs(x[top]) > 0.1 else { return nil }
        return Double(from + Int64(top)) / 48000
    }
}

switch args.first {
case "long":
    // The microphone runs 80 millionths too fast at 44.1 kHz, the call 60 too
    // slow at 48 kHz. Both hear a click at every whole minute.
    let hours = Double(arg(1) ?? "3")!, folder = URL(filePath: arg(2) ?? NSTemporaryDirectory() + "recordercheck-long")
    let store = RecordingStore(directory: folder)
    store.remove("long")
    nonisolated(unsafe) var problems = 0
    let session = try RecordingSession(id: "long", startedAt: Date(), room: false, info: [:], store: store, transcript: nil, onLevels: { _ in }, onProblem: { _ in problems += 1 })
    let clock = HostClock.real, began = clock.now()
    let t0 = 1000.0, end = hours * 3600
    session.begin(at: t0)
    struct Device { var rate: Double, real: Double, n: Int, at = 0, tone: Float }
    var devices: [(SoundOrigin, Device)] = [
        (.me, Device(rate: 44100, real: 44100 * (1 + 80e-6), n: 4410, tone: 0.021)),
        (.others, Device(rate: 48000, real: 48000 * (1 - 60e-6), n: 4800, tone: 0.013)),
    ]
    var top = 0, now = 0.0, lost = 0
    var report = 600.0
    while now < end {
        for i in devices.indices {
            let (origin, d) = devices[i]
            while Double(d.n + devices[i].1.at) / d.real <= now {
                let first = devices[i].1.at
                var s = [Float](repeating: 0, count: d.n)
                for k in 0..<d.n { s[k] = 0.03 * sin(Float((first + k) % 100_000) * d.tone) }
                // The click of the minute that is in this piece.
                let from = Double(first) / d.real, minute = (from / 60).rounded(.up) * 60
                let k = Int((minute - from) * d.real)
                if minute > 0, k < d.n { for j in k..<min(d.n, k + 12) { s[j] = 0.9 } }
                devices[i].1.at += d.n
                // The call loses a second of sound every ten minutes.
                if origin == .others, from.truncatingRemainder(dividingBy: 600) > 300, from.truncatingRemainder(dividingBy: 600) < 301 { lost += 1; continue }
                // Time stamps are not exact either.
                session.push(Sound(samples: s, rate: d.rate, host: t0 + from + Double((first / d.n * 7919) % 21 - 10) / 1e4), from: origin, now: t0 + now)
            }
        }
        now += 0.1
        if Int(now * 10) % 50 == 0 { _ = session.seconds(now: t0 + now) } // waits for the queue
        if now >= report { top = max(top, megabytes()); report += 600; out("\(Int(now / 60)) min: \(megabytes()) MB") }
    }
    try await session.end(at: t0 + end, clock: clock)
    out("recorded \(hours) h in \(Int(clock.now() - began)) s, at most \(top) MB, \(lost) pieces lost, \(problems) problems")
    let t = clock.now()
    let f = try await store.finish("long")
    out("files made in \(String(format: "%.1f", clock.now() - t)) s")
    show(f)
    let places = [1, 30, 60, 90, 120, 179].map { Double($0) * 60 }.filter { $0 < end - 1 }
    let a = try clicks(f.parts[.me]!.url, near: places), b = try clicks(f.parts[.others]!.url, near: places)
    var worst = 0.0
    for (i, p) in places.enumerated() {
        guard let x = a[i], let y = b[i] else { out("no click at \(p)"); worst = 1; continue }
        out(String(format: "click at %6.0f s: me %+.1f ms, others %+.1f ms", p, (x - p) * 1000, (y - p) * 1000))
        worst = max(worst, abs(x - p), abs(y - p))
    }
    store.remove("long")
    exit(worst < 0.01 && problems == 0 ? 0 : 1)

case "record" where args.count > 3:
    let store = RecordingStore(directory: URL(filePath: args[3]))
    let speed = Double(arg(5) ?? "1")!
    let recorder = MeetingRecorder(store: store, standIn: RecorderStandIn(me: args[1], others: arg(2), drift: 100, speed: speed, loops: arg(6) != nil))
    let events = recorder.events()
    let began = Date()
    func at() -> String { String(format: "%6.2f", Date().timeIntervalSince(began) * speed) }
    let printing = Task {
        for await e in events {
            switch e {
            case .state(let s): out("\(at())  STATE \(s)")
            case .segments(let l): for s in l { out("\(at())  \(s.final ? "FINAL" : "     ") \(s.key) \(s.startMs)-\(s.endMs)  \(s.text)") }
            case .notice(let n): out("\(at())  NOTICE \(n.kind): \(n.text) \(n.hint ?? "")")
            case .noticeOver(let k): out("\(at())  OVER \(k)")
            case .finished: out("\(at())  DONE")
            }
        }
    }
    let id = "check-\(getpid())"
    out("ID \(id)")
    try await recorder.start(RecordingRequest(id: id, kind: arg(2) == nil ? .room : .call(.everything), language: arg(4).map { Locale(identifier: $0) }))
    let long = arg(6).flatMap(Double.init) ?? [args[1], arg(2)].compactMap { $0 }.compactMap { try? AVAudioFile(forReading: URL(filePath: $0)) }.map { Double($0.length) / $0.processingFormat.sampleRate }.max() ?? 5
    let stopAt = Date().addingTimeInterval((long + 0.5) / speed)
    var top = 0
    while Date() < stopAt, recorder.state.isActive { try await Task.sleep(for: .milliseconds(200)); top = max(top, megabytes()) }
    let f = try await recorder.stop()
    try await Task.sleep(for: .milliseconds(200))
    printing.cancel()
    show(f)
    out("at most \(top) MB")
    for s in f.segments { out("  [\(s.startMs)] \(s.speaker): \(s.text)") }

case "list" where args.count > 1:
    for r in RecordingStore(directory: URL(filePath: args[1])).all() { out("\(r.id) \(r.startedAt) \(r.durationMs) ms finished=\(r.isFinished)") }

case "finish" where args.count > 2:
    show(try await RecordingStore(directory: URL(filePath: args[1])).finish(args[2]))

case "permissions":
    out("microphone \(await RecorderPermissions.microphone()), sound of other apps \(await RecorderPermissions.systemSound())")

#if os(macOS)
case "processes":
    for l in MacCheck.processes() { out(l) }

case "calls":
    let w = CallWatcher()
    let events = w.events()
    w.start()
    out("now: \(w.calls.map(\.name))")
    let t = Task { for await e in events { out("\(Date()) \(e)") } }
    try await Task.sleep(for: .seconds(Double(arg(1) ?? "30")!))
    t.cancel()

case "play" where args.count > 1:
    // Only started by "tap": the sound goes into its muted tap.
    try await Task.sleep(for: .seconds(1))
    try await MacCheck.play(args[1])

case "tap" where args.count > 1:
    guard await RecorderPermissions.systemSound() == .granted else {
        out("The permission for the sound of other apps is missing. Nothing was started.")
        exit(3)
    }
    out(try await MacCheck.tap(args[1]))
#endif

default:
    out("long | record | list | finish | permissions | processes | calls | tap (see main.swift)")
}
