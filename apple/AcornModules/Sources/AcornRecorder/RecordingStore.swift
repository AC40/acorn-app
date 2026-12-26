import Foundation

/// What is known about a recording, in `recording.json` beside its sound.
struct Manifest: Codable, Equatable {
    var version = 1
    var id: String
    var startedAt: Date
    var parts: [RecordingPart]
    var priming: Int
    /// Set when it was stopped in order: the length in samples (48 kHz).
    var samples: Int?
    var endedAt: Date?
    /// All .m4a files are there.
    var finished = false

    static let name = "recording.json"

    func save(in folder: URL) throws {
        let e = JSONEncoder()
        e.dateEncodingStrategy = .iso8601
        e.outputFormatting = [.prettyPrinted, .sortedKeys]
        let url = folder.appending(path: Self.name)
        do { try e.encode(self).write(to: url, options: .atomic) } catch { throw RecorderProblem.disk(error) }
        FileCare.protect(url)
    }

    static func load(_ folder: URL) -> Manifest? {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .iso8601
        return (try? Data(contentsOf: folder.appending(path: name))).flatMap { try? d.decode(Manifest.self, from: $0) }
    }
}

/// The recordings on this device, one folder each. What was recorded stays here
/// until the app says that the server has it (`remove`).
public struct RecordingStore: Sendable {
    public let directory: URL

    public init(directory: URL) { self.directory = directory }

    /// `Application Support/<bundle id>/Recordings`: not in backups, not purged.
    public static var standard: RecordingStore {
        let base = URL.applicationSupportDirectory.appending(path: Bundle.main.bundleIdentifier ?? "Acorn")
        return RecordingStore(directory: base.appending(path: "Recordings"))
    }

    /// An id from outside must not lead to another folder.
    func folder(_ id: String) -> URL {
        let safe = String(id.map { $0.isASCII && ($0.isLetter || $0.isNumber || "-_".contains($0)) ? $0 : "_" })
        return directory.appending(path: safe.isEmpty ? "_" : safe, directoryHint: .isDirectory)
    }

    func make(_ manifest: Manifest) throws -> URL {
        let f = folder(manifest.id)
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            FileCare.protect(directory)
            var d = directory
            var v = URLResourceValues()
            v.isExcludedFromBackup = true
            try? d.setResourceValues(v)
            // Never over an older recording with the same id.
            if FileManager.default.fileExists(atPath: f.path) { throw RecorderProblem.diskFailed(String(localized: "There is a recording with this id already.")) }
            try FileManager.default.createDirectory(at: f, withIntermediateDirectories: false)
            FileCare.protect(f)
        } catch { throw RecorderProblem.disk(error) }
        return f
    }

    /// Everything that is here, oldest first.
    public func all() -> [StoredRecording] {
        let folders = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)) ?? []
        return folders.compactMap { f in
            guard let m = Manifest.load(f) else { return nil }
            let samples = m.samples ?? {
                let d = (try? Data(contentsOf: f.appending(path: "mix.aac"), options: .alwaysMapped)) ?? Data()
                return max(0, ADTS.packets(d).count * AACEncoder.packetSamples - m.priming)
            }()
            return StoredRecording(id: m.id, startedAt: m.startedAt, isRoom: m.parts == [.mix], durationMs: Self.ms(samples), isFinished: m.finished)
        }
        .sorted { $0.startedAt < $1.startedAt }
    }

    /// Deletes it. Call it when the server has everything, or to throw it away.
    public func remove(_ id: String) {
        try? FileManager.default.removeItem(at: folder(id))
    }

    /// Makes the .m4a files. Safe to call again: after a crash, a full disk, or
    /// when they are there already. The sound as it was recorded is deleted
    /// only when its .m4a is whole.
    public func finish(_ id: String) async throws -> FinishedRecording {
        try await Task.detached(priority: .userInitiated) { try finishNow(id) }.value
    }

    func finishNow(_ id: String) throws -> FinishedRecording {
        let f = folder(id)
        guard var m = Manifest.load(f) else { throw RecorderProblem.missing }
        if !m.finished {
            let left = m.parts.filter { !FileManager.default.fileExists(atPath: f.appending(path: "\($0.rawValue).m4a").path) }
            var sound: [RecordingPart: (data: Data, packets: [Range<Int>])] = [:]
            for p in left {
                // Never silence in place of sound that is there and cannot be read now.
                do {
                    let d = try Data(contentsOf: f.appending(path: "\(p.rawValue).aac"), options: .alwaysMapped)
                    sound[p] = (d, ADTS.packets(d))
                } catch { throw RecorderProblem.disk(error) }
            }
            if m.samples == nil {
                // Cut off: the longest part counts, the others get silence.
                let longest = sound.values.map(\.packets.count).max() ?? 0
                m.samples = max(0, longest * AACEncoder.packetSamples - m.priming)
                let end = (try? FileManager.default.attributesOfItem(atPath: f.appending(path: "mix.aac").path)[.modificationDate] as? Date) ?? m.startedAt
                // Whole seconds, as in the file.
                m.endedAt = Date(timeIntervalSince1970: end.timeIntervalSince1970.rounded(.down))
                try m.save(in: f)
            }
            let samples = m.samples ?? 0
            guard samples > 0 else { throw RecorderProblem.empty }
            let count = (samples + m.priming + AACEncoder.packetSamples - 1) / AACEncoder.packetSamples
            let silence = sound.values.contains { $0.packets.count < count } ? try AACEncoder.silence() : Data()
            for (p, s) in sound {
                let to = f.appending(path: "\(p.rawValue).m4a")
                try M4AFile.write(packets: s.packets, of: s.data, padding: silence, count: count, samples: samples, priming: m.priming, to: to)
                try? FileManager.default.removeItem(at: f.appending(path: "\(p.rawValue).aac"))
            }
            m.finished = true
            try m.save(in: f)
        }
        var files: [RecordingPart: FinishedRecording.File] = [:]
        for p in m.parts {
            let url = f.appending(path: "\(p.rawValue).m4a")
            guard let n = try? FileManager.default.attributesOfItem(atPath: url.path)[.size] as? Int else { throw RecorderProblem.missing }
            files[p] = .init(url: url, bytes: n)
        }
        return FinishedRecording(id: m.id, startedAt: m.startedAt, endedAt: m.endedAt ?? m.startedAt, durationMs: Self.ms(m.samples ?? 0), parts: files)
    }

    static func ms(_ samples: Int) -> Int { Int((Double(samples) / Track.rate * 1000).rounded()) }
}
