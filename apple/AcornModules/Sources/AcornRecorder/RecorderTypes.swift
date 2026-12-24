import Foundation

/// The three sound files of a recording.
public enum RecordingPart: String, Codable, Sendable, CaseIterable, Hashable {
    /// Everything together, to play.
    case mix
    /// The microphone.
    case me
    /// The sound of the call.
    case others
}

/// Whose sound the Mac records in a call.
public enum CallSound: Sendable, Equatable {
    /// One app with its helper processes (a browser, Teams, …), by its bundle id.
    case app(String)
    /// Every app except this one.
    case everything
}

/// What to record.
public struct RecordingRequest: Sendable, Equatable {
    public enum Kind: Sendable, Equatable {
        /// The sound of a call and the microphone (Mac only).
        case call(CallSound)
        /// People in one room: only the microphone.
        case room
    }

    /// The id of the meeting. It names the folder of the recording.
    public var id: String
    public var kind: Kind
    /// The id (Core Audio UID) of a microphone. nil: in a call the one the call
    /// app uses, else the system's.
    public var microphone: String?
    /// The language people speak. nil: the device's language, or English.
    public var language: Locale?
    /// Write down live what is said.
    public var liveTranscript: Bool
    /// Kept with the recording, for the app (title, bot, server, …). No secrets.
    public var info: [String: String]

    public init(id: String = UUID().uuidString, kind: Kind, microphone: String? = nil, language: Locale? = nil, liveTranscript: Bool = true, info: [String: String] = [:]) {
        self.id = id
        self.kind = kind
        self.microphone = microphone
        self.language = language
        self.liveTranscript = liveTranscript
        self.info = info
    }

    var parts: [RecordingPart] { kind == .room ? [.mix] : [.mix, .me, .others] }
}

public enum PauseReason: String, Codable, Sendable {
    /// The user tapped Pause.
    case user
    /// A phone call, Siri or another app took the microphone.
    case interrupted
    /// The Mac slept.
    case sleep
}

public enum RecorderState: Sendable, Equatable {
    case idle
    case askingPermission
    case recording
    case paused(PauseReason)
    /// The files are being closed and made ready to play.
    case finishing
    case failed(RecorderProblem)

    /// A recording is open.
    public var isActive: Bool {
        switch self {
        case .recording, .paused: true
        default: false
        }
    }
}

/// How loud it is now, 0...1.
public struct RecorderLevels: Sendable, Equatable {
    public var me: Double
    /// Always 0 for a talk in a room.
    public var others: Double
    public init(me: Double = 0, others: Double = 0) { self.me = me; self.others = others }
}

/// A piece of the live transcript, as `POST /api/meetings/{id}/segments` wants it.
public struct TranscriptSegment: Codable, Sendable, Equatable, Identifiable {
    /// Raw values are the words of the protocol. In a room there is one track
    /// for everybody; its lines are `others`.
    public enum Speaker: String, Codable, Sendable { case me, others }

    /// The same key again replaces the older one.
    public var key: String
    public var startMs: Int
    public var endMs: Int
    public var speaker: Speaker
    /// Empty (with `final`): take the line away. It was only the loudspeaker,
    /// heard by the microphone.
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

/// A time without recording. `atMs` is the place in the recording.
public struct RecordedPause: Codable, Sendable, Equatable {
    public var atMs: Int
    public var from: Date
    public var to: Date?
    public var reason: PauseReason
}

/// A recording whose files are ready to send.
public struct FinishedRecording: Sendable, Equatable {
    public struct File: Sendable, Equatable {
        public var url: URL
        public var bytes: Int
        public var contentType: String { "audio/mp4" }
    }

    public var id: String
    public var startedAt: Date
    public var endedAt: Date
    /// Without the pauses. The same for all parts.
    public var durationMs: Int
    public var parts: [RecordingPart: File]
    public var pauses: [RecordedPause]
    /// The final lines of the live transcript.
    public var segments: [TranscriptSegment]
    public var info: [String: String]
}

/// A recording on this device that was not removed yet.
public struct StoredRecording: Sendable, Equatable, Identifiable {
    public var id: String
    public var startedAt: Date
    public var isRoom: Bool
    public var durationMs: Int
    /// False: Acorn was closed in the middle of it. `finish` makes the files.
    /// True: the files are there and wait to be sent.
    public var isFinished: Bool
    public var info: [String: String]
}

/// What the app can tell the user while it records.
public struct RecorderNotice: Sendable, Equatable, Identifiable {
    public enum Kind: String, Sendable {
        /// The permission for the sound of other apps is missing.
        case soundRefused
        /// The call app plays, but only silence arrives: most likely the permission.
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
    /// Where the user can fix it.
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
    /// New or changed lines.
    case segments([TranscriptSegment])
    case notice(RecorderNotice)
    /// The reason for the notice is gone.
    case noticeOver(RecorderNotice.Kind)
    /// Also when the recorder stopped by itself.
    case finished(FinishedRecording)
}
