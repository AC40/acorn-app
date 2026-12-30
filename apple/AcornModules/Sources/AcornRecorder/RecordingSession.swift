import Accelerate
import Foundation

package enum SoundOrigin: Sendable, Hashable {
    case me
    case others
}

package final class RecordingSession: @unchecked Sendable {
    static let piece = Int(Track.rate / 10)
    static let patience = Int(Track.rate)
    static let settling = 0.4

    private let queue = DispatchQueue(label: "app.acorn.recorder", qos: .userInitiated)
    private let folder: URL
    private var manifest: Manifest
    private let tracks: [SoundOrigin: Track]
    private var writers: [RecordingPart: PartWriter] = [:]
    private let transcript: LiveTranscript?
    private let onLevels: @Sendable (RecorderLevels) -> Void
    private let onProblem: @Sendable (RecorderProblem) -> Void

    private var before = 0
    private var since: Double?
    private var done = 0
    private var levels = RecorderLevels()
    private var quietVoice = QuietVoice()
    private var lastSync = 0
    private var failed = false
    private var lastHeard: [SoundOrigin: Double] = [:]

    package init(id: String, startedAt: Date, room: Bool, store: RecordingStore, transcript: LiveTranscript?,
                 onLevels: @escaping @Sendable (RecorderLevels) -> Void, onProblem: @escaping @Sendable (RecorderProblem) -> Void) throws {
        manifest = Manifest(id: id, startedAt: startedAt, parts: room ? [.mix] : [.mix, .me, .others], priming: 0)
        folder = try store.make(manifest)
        do {
            for p in manifest.parts { writers[p] = try PartWriter(url: folder.appending(path: "\(p.rawValue).aac")) }
            manifest.priming = writers[.mix]!.priming
            try manifest.save(in: folder)
        } catch {
            writers = [:]
            store.remove(id)
            throw RecorderProblem.disk(error)
        }
        tracks = room ? [.me: Track()] : [.me: Track(), .others: Track()]
        self.transcript = transcript
        self.onLevels = onLevels
        self.onProblem = onProblem
    }

    package func push(_ sound: Sound, from origin: SoundOrigin, now: Double) {
        queue.async { [self] in
            guard let since, let track = tracks[origin] else { return }
            lastHeard[origin] = now
            let host = sound.host ?? now - Double(sound.samples.count) / sound.rate
            track.add(sound, at: Double(before) + (host - since) * Track.rate)
            advance(now)
        }
    }

    package func lastSound(from origin: SoundOrigin) -> Double? { queue.sync { lastHeard[origin] } }

    package func tick(now: Double) { queue.async { [self] in advance(now) } }

    package func seconds(now: Double) -> Double { queue.sync { Double(place(now)) / Track.rate } }

    package func begin(at host: Double) {
        queue.sync {
            guard since == nil else { return }
            since = host
            lastHeard = [:]
        }
    }

    private func settle(_ host: Double, clock: HostClock) async {
        let limit = clock.now() + Self.settling
        while clock.now() < limit {
            let ready = queue.sync { since == nil || tracks.values.allSatisfy { $0.end >= place(host) } }
            if ready { return }
            try? await Task.sleep(for: .milliseconds(15))
        }
    }

    package func pause(at host: Double, clock: HostClock) async {
        await settle(host, clock: clock)
        queue.sync {
            guard since != nil else { return }
            stop(host)
            do { for w in writers.values { try w.flush() } } catch { fail(error) }
        }
        onLevels(RecorderLevels())
    }

    package func end(at host: Double, clock: HostClock) async throws {
        await settle(host, clock: clock)
        let problem: RecorderProblem? = queue.sync {
            if since != nil { stop(host) }
            var problem: RecorderProblem?
            for w in writers.values { do { try w.close() } catch { problem = .disk(error) } }
            if problem == nil, !failed { manifest.samples = done }
            manifest.endedAt = Date()
            do { try manifest.save(in: folder) } catch { problem = .disk(error) }
            return problem
        }
        await transcript?.finish()
        if let problem { throw problem }
    }

    package func drop() async {
        queue.sync { since = nil; writers = [:] }
        await transcript?.cancel()
    }

    private func place(_ host: Double) -> Int {
        guard let since else { return before }
        return before + Int((max(0, host - since) * Track.rate).rounded())
    }

    private func stop(_ host: Double) {
        let to = max(done, place(host))
        write(to: to)
        before = to
        since = nil
        for t in tracks.values { t.reset(at: to) }
    }

    private func advance(_ now: Double) {
        guard since != nil else { return }
        let here = place(now)
        let ready = min(tracks.values.map(\.end).min() ?? 0, here)
        let to = max(ready, here - Self.patience)
        write(to: done + (to - done) / Self.piece * Self.piece)
    }

    private func write(to: Int) {
        while done < to {
            let next = min(to, done + Self.piece)
            autoreleasepool { writePiece(next) }
            done = next
        }
        if done - lastSync > Int(Track.rate) * 15 {
            lastSync = done
            for w in writers.values { w.sync() }
        }
    }

    private func writePiece(_ to: Int) {
        let others = tracks[.others]?.take(to: to)
        let me = quietVoice.raise(tracks[.me]!.take(to: to), others: others)
        do {
            if failed {
            } else if let others {
                try writers[.me]?.add(me)
                try writers[.others]?.add(others)
                try writers[.mix]?.add(Mixer.mix(me, others))
            } else {
                try writers[.mix]?.add(me)
            }
        } catch { fail(error) }
        let l = RecorderLevels(me: Mixer.level(me, last: levels.me), others: others.map { Mixer.level($0, last: levels.others) } ?? 0)
        levels = l
        onLevels(l)
        transcript?.feed(me: me, others: others, at: done)
    }

    private func fail(_ error: any Error) {
        guard !failed else { return }
        failed = true
        onProblem(.disk(error))
    }
}

enum Mixer {
    static func mix(_ a: [Float], _ b: [Float]) -> [Float] {
        var out = vDSP.add(a, b)
        if vDSP.maximumMagnitude(out) > 0.8 {
            for i in out.indices {
                let x = abs(out[i])
                if x > 0.8 { out[i] = (0.8 + 0.2 * tanh((x - 0.8) / 0.2)) * (out[i] < 0 ? -1 : 1) }
            }
        }
        return out
    }

    static func level(_ samples: [Float], last: Double) -> Double {
        let rms = samples.isEmpty ? 0 : Double(vDSP.rootMeanSquare(samples))
        let now = rms > 0 ? min(1, max(0, (20 * log10(rms) + 60) / 50)) : 0
        return max(now, last * 0.75 - 0.01, 0)
    }
}
