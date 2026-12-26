import Foundation

// What the app needs from a recorder. The recorder itself is in the module
// AcornRecorder; the app hands it to `RecordingDesk.recorder` at its start.
// Everything in the app works without one: then nothing offers to record.

public enum RecordingSource: String, Codable, Hashable, Sendable {
    /// The sound of a call in any app of this Mac, and the microphone.
    case mac
    /// The microphone of this device: a talk in one room.
    case room

    public var meetingSource: MeetingSource { self == .mac ? .mac : .room }
}

public enum RecordingState: Hashable, Sendable {
    case idle
    /// The system's question for the microphone or the system sound is open.
    case askingPermission
    case recording
    case paused
    /// Stopped; the files are being closed.
    case finishing
    /// Words for the user. What was recorded until then is in `stored`.
    case failed(String)

    /// Sound is being kept, or was a moment ago.
    public var isActive: Bool {
        switch self {
        case .askingPermission, .recording, .paused, .finishing: true
        case .idle, .failed: false
        }
    }
}

public struct RecordingLevels: Hashable, Sendable {
    /// How loud the microphone is, 0…1.
    public var me: Double
    /// How loud the others are, 0…1 (`mac` only).
    public var others: Double
    public init(me: Double = 0, others: Double = 0) {
        self.me = me
        self.others = others
    }
}

public enum RecordingPermission: String, Hashable, Sendable, Identifiable, CaseIterable {
    case microphone
    /// "System audio recording" on the Mac.
    case systemAudio
    public var id: String { rawValue }
    public enum Status: Hashable, Sendable { case allowed, notAsked, denied }
}

public struct RecordedFile: Hashable, Sendable {
    public var part: MeetingAudioPart
    public var url: URL
    /// "audio/mp4".
    public var contentType: String
    public init(part: MeetingAudioPart, url: URL, contentType: String = "audio/mp4") {
        self.part = part
        self.url = url
        self.contentType = contentType
    }
}

/// The closed files of one recording.
public struct FinishedRecording: Hashable, Sendable {
    /// The id given to `start`.
    public var meetingId: String
    /// `mix` always; `me` and `others` for a call on the Mac.
    public var files: [RecordedFile]
    public var durationMs: Int
    public var endedAt: Date
    public init(meetingId: String, files: [RecordedFile], durationMs: Int, endedAt: Date) {
        self.meetingId = meetingId
        self.files = files
        self.durationMs = durationMs
        self.endedAt = endedAt
    }
}

/// A recording that is on this device and was not discarded yet.
public struct StoredRecording: Hashable, Identifiable, Sendable {
    /// The id given to `start`.
    public var id: String
    public var source: RecordingSource
    public var startedAt: Date
    /// 0 when it is not known.
    public var durationMs: Int
    public init(id: String, source: RecordingSource, startedAt: Date, durationMs: Int) {
        self.id = id
        self.source = source
        self.startedAt = startedAt
        self.durationMs = durationMs
    }
}

/// A call that just started in an app of this Mac.
public struct DetectedCall: Hashable, Identifiable, Sendable {
    /// The same for as long as the call goes on.
    public var id: String
    /// "Slack", as the user knows the app.
    public var app: String
    /// What `start` needs to record only this app (a bundle id).
    public var appId: String
    public init(id: String, app: String, appId: String) {
        self.id = id
        self.app = app
        self.appId = appId
    }
}

public enum RecordingOutput: Sendable {
    /// Lines written on this device while it records. The same key replaces a line.
    case segments(meetingId: String, [RecordedSegment])
    /// The files are closed and can be sent.
    case finished(FinishedRecording)
    /// It stopped by itself, with words for the user. What it has is in `stored`.
    case failed(meetingId: String, String)
}

/// The recorder. Make the class `@Observable`, so that the views follow it.
///
/// `meetingId` is an id of the app's own (a UUID), not the id on the server:
/// a recording can start without a connection.
@MainActor
public protocol MeetingRecording: AnyObject {
    /// What this device can record: both on the Mac, `room` on the iPhone.
    var sources: Set<RecordingSource> { get }
    var state: RecordingState { get }
    /// Read about ten times a second by the bar's own layer, not by SwiftUI.
    /// It should not be observed (`@ObservationIgnored`).
    var levels: RecordingLevels { get }
    /// Seconds recorded, without pauses.
    var elapsed: TimeInterval { get }
    /// Something the user should know while it records ("The microphone is silent").
    var warning: String? { get }
    /// One reader for the whole run of the app.
    var output: AsyncStream<RecordingOutput> { get }

    func permission(_ p: RecordingPermission) -> RecordingPermission.Status
    /// Opens the page of the system's settings for it.
    func openSettings(for p: RecordingPermission)

    /// Asks for what is missing and records. Returns when the state is
    /// `recording` or `failed`.
    /// - language: "de", or nil to find it out.
    /// - app: the bundle id of the app to hear, nil for all sound of the Mac.
    func start(source: RecordingSource, meetingId: String, language: String?, app: String?) async
    func pause()
    func resume()
    /// `finished` comes through `output` once the files are closed.
    func stop()

    /// All recordings on this device, also one that a crash interrupted.
    var stored: [StoredRecording] { get }
    /// Repairs and closes the files of a stored recording. Also for one that
    /// ended normally: gives its files again after the app was started anew.
    func close(_ id: String) async throws -> FinishedRecording
    /// Deletes the files: they are on the server, or the user threw them away.
    func discard(_ id: String)

    /// The call the Mac could take notes of now. Nil when none, when it was
    /// dismissed, or while `offersCalls` is off.
    var call: DetectedCall? { get }
    /// The user's switch (Settings › Meetings), set by the app.
    var offersCalls: Bool { get set }
    func dismissCall()
}

extension MeetingRecording {
    /// What the source needs and the system does not allow yet.
    public func missing(for source: RecordingSource) -> [RecordingPermission] {
        let needed: [RecordingPermission] = source == .mac ? [.microphone, .systemAudio] : [.microphone]
        return needed.filter { permission($0) != .allowed }
    }
}
