import Foundation

public enum RecordingSource: String, Codable, Hashable, Sendable {
    case mac
    case room

    public var meetingSource: MeetingSource { self == .mac ? .mac : .room }
}

public enum RecordingState: Hashable, Sendable {
    case idle
    case askingPermission
    case recording
    case paused
    case finishing
    case failed(String)

    public var isActive: Bool {
        switch self {
        case .askingPermission, .recording, .paused, .finishing: true
        case .idle, .failed: false
        }
    }
}

public struct RecordingLevels: Hashable, Sendable {
    public var me: Double
    public var others: Double
    public init(me: Double = 0, others: Double = 0) {
        self.me = me
        self.others = others
    }
}

public enum RecordingLanguage: Hashable, Sendable {
    case detecting
    case downloading(String)
    case hearing(String)
    case failed
}

public enum RecordingPermission: String, Hashable, Sendable, Identifiable, CaseIterable {
    case microphone
    case systemAudio
    public var id: String { rawValue }
    public enum Status: Hashable, Sendable { case allowed, notAsked, denied }
}

public struct RecordedFile: Hashable, Sendable {
    public var part: MeetingAudioPart
    public var url: URL
    public var contentType: String
    public init(part: MeetingAudioPart, url: URL, contentType: String = "audio/mp4") {
        self.part = part
        self.url = url
        self.contentType = contentType
    }
}

public struct FinishedRecording: Hashable, Sendable {
    public var meetingId: String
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

public struct StoredRecording: Hashable, Identifiable, Sendable {
    public var id: String
    public var source: RecordingSource
    public var startedAt: Date
    public var durationMs: Int
    public init(id: String, source: RecordingSource, startedAt: Date, durationMs: Int) {
        self.id = id
        self.source = source
        self.startedAt = startedAt
        self.durationMs = durationMs
    }
}

public struct DetectedCall: Hashable, Identifiable, Sendable {
    public var id: String
    public var app: String
    public var appId: String
    public init(id: String, app: String, appId: String) {
        self.id = id
        self.app = app
        self.appId = appId
    }
}

public enum RecordingOutput: Sendable {
    case segments(meetingId: String, [RecordedSegment])
    case finished(FinishedRecording)
    case failed(meetingId: String, String)
}

@MainActor
public protocol MeetingRecording: AnyObject {
    var sources: Set<RecordingSource> { get }
    var state: RecordingState { get }
    var levels: RecordingLevels { get }
    var elapsed: TimeInterval { get }
    var warning: String? { get }
    var language: RecordingLanguage? { get }
    var output: AsyncStream<RecordingOutput> { get }

    func permission(_ p: RecordingPermission) -> RecordingPermission.Status
    func openSettings(for p: RecordingPermission)

    func start(source: RecordingSource, meetingId: String, language: String?, app: String?) async
    func pause()
    func resume()
    func stop()
    func setLanguage(_ code: String?)

    var stored: [StoredRecording] { get }
    func close(_ id: String) async throws -> FinishedRecording
    func discard(_ id: String)

    var call: DetectedCall? { get }
    var offersCalls: Bool { get set }
    func dismissCall()
}

extension MeetingRecording {
    public func missing(for source: RecordingSource) -> [RecordingPermission] {
        let needed: [RecordingPermission] = source == .mac ? [.microphone, .systemAudio] : [.microphone]
        return needed.filter { permission($0) != .allowed }
    }
}
