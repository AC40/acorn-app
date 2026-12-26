import AcornKit
import Foundation
import Observation

/// A recorder that hears nothing: for previews, pictures and tests of the app.
@MainActor
@Observable
public final class FakeRecorder: MeetingRecording {
    public var sources: Set<RecordingSource>
    public var state: RecordingState = .idle
    public var elapsed: TimeInterval = 0
    public var warning: String?
    public var stored: [StoredRecording] = []
    public var call: DetectedCall?
    public var offersCalls = true
    public var permissions: [RecordingPermission: RecordingPermission.Status] = [.microphone: .allowed, .systemAudio: .allowed]
    /// The sound it hands over. Without one it makes up a small file.
    @ObservationIgnored public var file: URL?
    /// Runs its clock; off for pictures, which should be the same each time.
    public var runs = false
    @ObservationIgnored public private(set) var discarded: [String] = []
    @ObservationIgnored public let output: AsyncStream<RecordingOutput>
    @ObservationIgnored private let out: AsyncStream<RecordingOutput>.Continuation
    @ObservationIgnored private var clock: Task<Void, Never>?
    @ObservationIgnored private var current: String?

    public init(sources: Set<RecordingSource> = [.mac, .room]) {
        self.sources = sources
        (output, out) = AsyncStream.makeStream()
    }

    /// Two people who take turns.
    public var levels: RecordingLevels {
        guard state == .recording else { return RecordingLevels() }
        let t = runs ? Date.timeIntervalSinceReferenceDate : 2.2
        let wave = abs(sin(t * 7) * 0.6 + sin(t * 17) * 0.4), mine = sin(t * 0.7) > 0
        return RecordingLevels(me: mine ? wave : 0.04, others: mine ? 0.06 : wave)
    }

    public func permission(_ p: RecordingPermission) -> RecordingPermission.Status { permissions[p] ?? .notAsked }
    public func openSettings(for p: RecordingPermission) {}

    public func start(source: RecordingSource, meetingId: String, language: String?, app: String?) async {
        for p in missing(for: source) {
            guard permission(p) != .denied else { state = .failed("Acorn may not use the \(p == .microphone ? "microphone" : "sound of this Mac")."); return }
            permissions[p] = .allowed
        }
        current = meetingId
        call = nil
        state = .recording
        stored.append(StoredRecording(id: meetingId, source: source, startedAt: Date(), durationMs: 0))
        guard runs else { return }
        clock = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                guard let self else { return }
                if self.state == .recording { self.elapsed += 1 }
            }
        }
    }
    public func pause() { if state == .recording { state = .paused } }
    public func resume() { if state == .paused { state = .recording } }
    public func stop() {
        guard let id = current else { return }
        clock?.cancel()
        current = nil
        state = .idle
        out.yield(.finished(files(id)))
        elapsed = 0
    }
    /// It breaks off by itself.
    public func fail(_ words: String) {
        guard let id = current else { return }
        clock?.cancel()
        current = nil
        state = .failed(words)
        out.yield(.failed(meetingId: id, words))
    }
    /// A line it understood while it records.
    public func say(_ text: String) {
        guard let id = current else { return }
        out.yield(.segments(meetingId: id, [RecordedSegment(key: "1", startMs: 0, endMs: 900, speaker: .me, text: text, final: true)]))
    }
    public func close(_ id: String) async throws -> FinishedRecording { files(id) }
    public func discard(_ id: String) {
        discarded.append(id)
        stored.removeAll { $0.id == id }
    }
    public func dismissCall() { call = nil }

    private func files(_ id: String) -> FinishedRecording {
        let url = file ?? FileManager.default.temporaryDirectory.appendingPathComponent("fake-\(id).m4a")
        if file == nil { try? Data(repeating: 1, count: 64_000).write(to: url) }
        return FinishedRecording(meetingId: id, files: [RecordedFile(part: .mix, url: url)], durationMs: Int(elapsed * 1000), endedAt: Date())
    }
}
