import AcornKit
import AcornRecorder
import Foundation
import Observation
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// Plugs AcornRecorder into the app (`RecordingDesk.recorder`): records calls
/// on the Mac and talks in a room, and tells the app about calls that start.
@MainActor
@Observable
final class AppRecorder: MeetingRecording {
    @ObservationIgnored let output: AsyncStream<RecordingOutput>
    @ObservationIgnored private let out: AsyncStream<RecordingOutput>.Continuation
    @ObservationIgnored private let recorder: MeetingRecorder
    /// Its last lines come after the recorder has closed it.
    @ObservationIgnored private var recording = ""
    private(set) var call: AcornKit.DetectedCall?
    #if os(macOS)
    @ObservationIgnored private let watcher = CallWatcher()
    /// Calls the user said no to, or that were recorded. Until they end.
    @ObservationIgnored private var dismissed: Set<String> = []
    let sources: Set<RecordingSource> = [.mac, .room]
    #else
    let sources: Set<RecordingSource> = [.room]
    #endif

    init(recorder: MeetingRecorder = MeetingRecorder()) {
        self.recorder = recorder
        (output, out) = AsyncStream.makeStream()
        let events = recorder.events()
        Task { [weak self] in for await e in events { self?.pass(e) } }
        #if os(macOS)
        let calls = watcher.events()
        Task { [weak self] in for await e in calls { self?.heard(e) } }
        #endif
    }

    private func pass(_ e: RecorderEvent) {
        switch e {
        case .segments(let lines):
            out.yield(.segments(meetingId: recording, lines.map {
                RecordedSegment(key: $0.key, startMs: $0.startMs, endMs: $0.endMs, speaker: $0.speaker == .me ? .me : .others, text: $0.text, final: $0.final)
            }))
        case .finished(let f): out.yield(.finished(Self.files(f)))
        case .state(.failed(let p)): out.yield(.failed(meetingId: recording, Self.words(p.errorDescription, p.recoverySuggestion)))
        case .state, .notice, .noticeOver: break // read from the recorder
        }
    }

    private static func files(_ f: AcornRecorder.FinishedRecording) -> AcornKit.FinishedRecording {
        let parts: [(RecordingPart, MeetingAudioPart)] = [(.mix, .mix), (.me, .me), (.others, .others)]
        return .init(meetingId: f.id, files: parts.compactMap { from, to in
            f.parts[from].map { RecordedFile(part: to, url: $0.url, contentType: $0.contentType) }
        }, durationMs: f.durationMs, endedAt: f.endedAt)
    }

    // MARK: State

    var state: RecordingState {
        switch recorder.state {
        case .idle: .idle
        case .askingPermission: .askingPermission
        case .recording: .recording
        case .paused: .paused
        case .finishing: .finishing
        case .failed(let p): .failed(Self.words(p.errorDescription, p.recoverySuggestion))
        }
    }
    var levels: RecordingLevels { .init(me: recorder.levels.me, others: recorder.levels.others) }
    var elapsed: TimeInterval { recorder.elapsed / .seconds(1) }
    /// The newest; that there is no live transcript matters least.
    var warning: String? {
        let n = recorder.notices.last { $0.kind != .noTranscript } ?? recorder.notices.last
        return n.map { Self.words($0.text, $0.hint) }
    }

    private static func words(_ parts: String?...) -> String { parts.compactMap(\.self).joined(separator: " ") }

    // MARK: Permissions

    func permission(_ p: RecordingPermission) -> RecordingPermission.Status {
        switch p == .microphone ? RecorderPermissions.microphoneNow : RecorderPermissions.systemSoundNow {
        case .granted: .allowed
        case .denied: .denied
        case .undetermined, .unknown: .notAsked
        }
    }

    func openSettings(for p: RecordingPermission) {
        guard let url = p == .microphone ? RecorderPermissions.microphoneSettings : RecorderPermissions.systemSoundSettings else { return }
        #if os(macOS)
        NSWorkspace.shared.open(url)
        #else
        UIApplication.shared.open(url)
        #endif
    }

    // MARK: Record

    func start(source: RecordingSource, meetingId: String, language: String?, app: String?) async {
        let kind: RecordingRequest.Kind = source == .room ? .room : .call(app.map { .app($0) } ?? .everything)
        #if os(macOS)
        dismissed.formUnion(watcher.calls.map(\.id)) // taken: not offered again after the recording
        call = nil
        #endif
        recording = meetingId
        // What goes wrong is in `state`.
        try? await recorder.start(RecordingRequest(id: meetingId, kind: kind, language: language.map(Locale.init(identifier:))))
    }

    func pause() { Task { await recorder.pause() } }
    // What goes wrong is in `warning`.
    func resume() { Task { try? await recorder.resume() } }
    func stop() { Task { _ = try? await recorder.stop() } }

    // MARK: Kept on this device

    var stored: [AcornKit.StoredRecording] {
        recorder.unfinished().map { .init(id: $0.id, source: $0.isRoom ? .room : .mac, startedAt: $0.startedAt, durationMs: $0.durationMs) }
    }
    func close(_ id: String) async throws -> AcornKit.FinishedRecording { Self.files(try await recorder.finish(id)) }
    func discard(_ id: String) {
        guard recorder.request?.id == id, recorder.state.isActive else { recorder.remove(id); return }
        Task { await recorder.discard() }
    }

    // MARK: Calls that start

    var offersCalls = false {
        didSet {
            #if os(macOS)
            guard offersCalls != oldValue else { return }
            if offersCalls { watcher.start() } else { watcher.stop(); call = nil; dismissed = [] }
            #endif
        }
    }

    func dismissCall() {
        #if os(macOS)
        if let call { dismissed.insert(call.id) }
        #endif
        call = nil
    }

    #if os(macOS)
    private func heard(_ e: CallEvent) {
        switch e {
        case .started(let c):
            guard offersCalls, !dismissed.contains(c.id), !state.isActive else { return }
            call = .init(id: c.id, app: c.name, appId: c.app)
        case .ended(let c):
            dismissed.remove(c.id)
            if call?.id == c.id { call = nil }
        }
    }
    #endif
}
