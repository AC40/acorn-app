import Foundation

public enum RecordingPart: String, Codable, Sendable, CaseIterable, Hashable {
    case mix
    case me
    case others
}

public enum CallSound: Sendable, Equatable {
    case app(String)
    case everything
}

public struct RecordingRequest: Sendable, Equatable {
    public enum Kind: Sendable, Equatable {
        case call(CallSound)
        case room
    }

    public var id: String
    public var kind: Kind
    public var language: Locale?
    public var liveTranscript: Bool

    public init(id: String, kind: Kind, language: Locale? = nil, liveTranscript: Bool = true) {
        self.id = id
        self.kind = kind
        self.language = language
        self.liveTranscript = liveTranscript
    }
}

public enum PauseReason: Sendable {
    case user
    case interrupted
    case sleep
}

public enum RecorderState: Sendable, Equatable {
    case idle
    case askingPermission
    case recording
    case paused(PauseReason)
    case finishing
    case failed(RecorderProblem)

    public var isActive: Bool {
        switch self {
        case .recording, .paused: true
        default: false
        }
    }
}

public struct RecorderLevels: Sendable, Equatable {
    public var me: Double
    public var others: Double
    public init(me: Double = 0, others: Double = 0) { self.me = me; self.others = others }
}

public struct TranscriptSegment: Sendable, Equatable, Identifiable {
    public enum Speaker: String, Sendable { case me, others }

    public var key: String
    public var startMs: Int
    public var endMs: Int
    public var speaker: Speaker
    public var text: String
    public var final: Bool

    public var id: String { key }

    public init(key: String, startMs: Int, endMs: Int, speaker: Speaker, text: String, final: Bool) {
        self.key = key
        self.startMs = startMs
        self.endMs = endMs
        self.speaker = speaker
        self.text = text
        self.final = final
    }
}

public struct FinishedRecording: Sendable, Equatable {
    public struct File: Sendable, Equatable {
        public var url: URL
        public var bytes: Int
        public var contentType: String { "audio/mp4" }
    }

    public var id: String
    public var startedAt: Date
    public var endedAt: Date
    public var durationMs: Int
    public var parts: [RecordingPart: File]
}

public struct StoredRecording: Sendable, Equatable, Identifiable {
    public var id: String
    public var startedAt: Date
    public var isRoom: Bool
    public var durationMs: Int
    public var isFinished: Bool
}

public struct RecorderNotice: Sendable, Equatable, Identifiable {
    public enum Kind: String, Sendable {
        case soundRefused
        case soundSilent
        case microphoneRefused
        case microphoneLost
        case microphoneChanged
        case soundLost
        case callAppQuit
        case interrupted
        case diskLow
        case stoppedDiskFull
        case noTranscript
    }

    public var kind: Kind
    public var text: String
    public var hint: String?
    public var settingsURL: URL?
    public var id: Kind { kind }

    public init(kind: Kind, text: String, hint: String? = nil, settingsURL: URL? = nil) {
        self.kind = kind
        self.text = text
        self.hint = hint
        self.settingsURL = settingsURL
    }
}

public enum RecorderEvent: Sendable, Equatable {
    case state(RecorderState)
    case segments([TranscriptSegment])
    case notice(RecorderNotice)
    case noticeOver(RecorderNotice.Kind)
    case finished(FinishedRecording)
}
