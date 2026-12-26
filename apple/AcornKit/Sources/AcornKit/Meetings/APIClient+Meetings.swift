import Foundation

/// A part of the sound of one meeting.
public enum MeetingAudioPart: String, Codable, Hashable, Sendable, CaseIterable {
    /// What is played.
    case mix
    /// The microphone, and the others, for the transcript (Mac).
    case me, others
}

/// `POST /api/meetings/recordings`.
public struct NewRecording: Codable, Hashable, Sendable {
    public var source: MeetingSource
    public var botId: String?
    public var title: String?
    public var app: String?
    public var startedAt: Date?
    public var language: String?
    /// The same id again gives the same meeting.
    public var clientId: String

    public init(source: MeetingSource, botId: String? = nil, title: String? = nil, app: String? = nil, startedAt: Date? = nil, language: String? = nil, clientId: String) {
        self.source = source
        self.botId = botId
        self.title = title
        self.app = app
        self.startedAt = startedAt
        self.language = language
        self.clientId = clientId
    }
}

/// `POST /api/meetings`.
public struct MeetingJoinRequest: Codable, Hashable, Sendable {
    public var url: String
    public var botId: String?
    public var title: String?
    public var joinAt: Date?
    public init(url: String, botId: String? = nil, title: String? = nil, joinAt: Date? = nil) {
        self.url = url
        self.botId = botId
        self.title = title
        self.joinAt = joinAt
    }
}

/// `PATCH /api/meetings/{id}`.
public struct MeetingPatch: Encodable, Hashable, Sendable {
    public struct Notes: Encodable, Hashable, Sendable {
        public var markdown: String?
        public var summary: String?
        public init(markdown: String? = nil, summary: String? = nil) {
            self.markdown = markdown
            self.summary = summary
        }
    }
    public var title: String?
    public var botId: String?
    public var notes: Notes?
    public init(title: String? = nil, botId: String? = nil, notes: Notes? = nil) {
        self.title = title
        self.botId = botId
        self.notes = notes
    }
}

public struct MeetingSpeakerPatch: Encodable, Hashable, Sendable {
    public var name: String?
    /// This speaker is the same person as another one.
    public var mergeInto: String?
    public var isMe: Bool?
    public init(name: String? = nil, mergeInto: String? = nil, isMe: Bool? = nil) {
        self.name = name
        self.mergeInto = mergeInto
        self.isMe = isMe
    }
}

public struct MeetingActionPatch: Encodable, Hashable, Sendable {
    public var done: Bool?
    public var text: String?
    public init(done: Bool? = nil, text: String? = nil) {
        self.done = done
        self.text = text
    }
}

/// `POST …/finish`.
public struct MeetingFinish: Encodable, Hashable, Sendable {
    public var durationMs: Int
    /// The size of each part in bytes.
    public var parts: [String: Int]
    public var endedAt: Date
    public init(durationMs: Int, parts: [String: Int], endedAt: Date) {
        self.durationMs = durationMs
        self.parts = parts
        self.endedAt = endedAt
    }
}

/// A line the recording device wrote itself, shown until the real transcript is there.
public struct RecordedSegment: Codable, Hashable, Sendable {
    public enum Speaker: String, Codable, Sendable { case me, others }
    /// The same key again replaces the older line.
    public var key: String
    public var startMs: Int
    public var endMs: Int
    public var speaker: Speaker
    public var text: String
    public var final: Bool
    public init(key: String, startMs: Int, endMs: Int, speaker: Speaker, text: String, final: Bool) {
        self.key = key
        self.startMs = startMs
        self.endMs = endMs
        self.speaker = speaker
        self.text = text
        self.final = final
    }
}

public enum MeetingExport: String, CaseIterable, Identifiable, Sendable {
    case md, txt, srt, vtt
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .md: String(localized: "Notes and transcript (Markdown)")
        case .txt: String(localized: "Transcript (text)")
        case .srt: String(localized: "Subtitles (SRT)")
        case .vtt: String(localized: "Subtitles (WebVTT)")
        }
    }
}

extension APIClient {
    private func path(_ id: String, _ rest: String = "") -> String { "/api/meetings/\(Self.esc(id))\(rest)" }

    // The list
    public func meetings(state: String? = nil, before: Date? = nil) async throws -> MeetingPage {
        var q = [URLQueryItem(name: "limit", value: "50")]
        if let state { q.append(URLQueryItem(name: "state", value: state)) }
        if let before { q.append(URLQueryItem(name: "before", value: RFC3339.format(before))) }
        return try await request(.get, "/api/meetings", query: q)
    }
    public func searchMeetings(_ text: String, botId: String? = nil, limit: Int = 40) async throws -> MeetingHits {
        var q = [URLQueryItem(name: "q", value: text), URLQueryItem(name: "limit", value: String(limit))]
        if let botId { q.append(URLQueryItem(name: "botId", value: botId)) }
        return try await request(.get, "/api/meetings", query: q)
    }
    public func joinMeeting(_ body: MeetingJoinRequest) async throws -> Meeting { try await request(.post, "/api/meetings", body: body) }
    public func newRecording(_ body: NewRecording) async throws -> Meeting { try await request(.post, "/api/meetings/recordings", body: body) }

    // One meeting
    public func meeting(_ id: String) async throws -> Meeting { try await request(.get, path(id)) }
    public func updateMeeting(_ id: String, _ patch: MeetingPatch) async throws -> Meeting { try await request(.patch, path(id), body: patch) }
    public func deleteMeeting(_ id: String) async throws { try await send(.delete, path(id)) }
    public func leaveMeeting(_ id: String) async throws -> Meeting { try await request(.post, path(id, "/leave"), body: Empty()) }
    /// Ends a recording whose device does not come back. Its sound can still arrive later.
    public func abandonMeeting(_ id: String) async throws -> Meeting { try await request(.post, path(id, "/abandon"), body: Empty()) }
    public func retryMeeting(_ id: String) async throws -> Meeting { try await request(.post, path(id, "/retry"), body: Empty()) }
    public func transcribeMeeting(_ id: String) async throws -> Meeting { try await request(.post, path(id, "/transcribe"), body: Empty()) }
    public func writeMeetingNotes(_ id: String, instructions: String? = nil, botId: String? = nil) async throws -> Meeting {
        struct Body: Encodable { var instructions: String?; var botId: String? }
        return try await request(.post, path(id, "/notes"), body: Body(instructions: instructions, botId: botId))
    }
    public func pauseMeeting(_ id: String) async throws { try await send(.post, path(id, "/pause"), body: Empty()) }
    public func resumeMeeting(_ id: String) async throws { try await send(.post, path(id, "/resume"), body: Empty()) }

    // Transcript
    public func meetingTranscript(_ id: String, after rev: Int? = nil) async throws -> MeetingSegments {
        try await request(.get, path(id, "/transcript"), query: rev.map { [URLQueryItem(name: "after", value: String($0))] } ?? [])
    }
    public func sendSegments(_ id: String, _ segments: [RecordedSegment]) async throws {
        struct Body: Encodable { var segments: [RecordedSegment] }
        try await send(.post, path(id, "/segments"), body: Body(segments: segments))
    }
    public func updateSegment(_ id: String, segment: String, text: String? = nil, speakerId: String? = nil) async throws -> MeetingSegment {
        struct Body: Encodable { var text: String?; var speakerId: String? }
        return try await request(.patch, path(id, "/segments/\(Self.esc(segment))"), body: Body(text: text, speakerId: speakerId))
    }
    public func updateSpeaker(_ id: String, speaker: String, _ patch: MeetingSpeakerPatch) async throws -> Meeting {
        try await request(.patch, path(id, "/speakers/\(Self.esc(speaker))"), body: patch)
    }

    // Actions
    public func addMeetingAction(_ id: String, text: String) async throws -> Meeting {
        struct Body: Encodable { var text: String }
        return try await request(.post, path(id, "/actions"), body: Body(text: text))
    }
    public func updateMeetingAction(_ id: String, action: String, _ patch: MeetingActionPatch) async throws -> Meeting {
        try await request(.patch, path(id, "/actions/\(Self.esc(action))"), body: patch)
    }
    public func deleteMeetingAction(_ id: String, action: String) async throws { try await send(.delete, path(id, "/actions/\(Self.esc(action))")) }
    public func giveMeetingAction(_ id: String, action: String, botId: String? = nil) async throws -> Meeting {
        struct Body: Encodable { var botId: String? }
        return try await request(.post, path(id, "/actions/\(Self.esc(action))/give"), body: Body(botId: botId))
    }

    // Sound
    public func finishMeeting(_ id: String, _ body: MeetingFinish) async throws -> Meeting { try await request(.post, path(id, "/finish"), body: body) }
    /// The sound to play. The player adds the headers and asks for ranges.
    public func meetingAudioRequest(_ id: String, download: Bool = false) throws -> URLRequest {
        try needsServer()
        var r = try makeRequest(.get, path(id, "/audio"), query: download ? [URLQueryItem(name: "download", value: "1")] : [])
        r.setValue("*/*", forHTTPHeaderField: "Accept")
        return r
    }
    /// Why the sound does not play, in the server's words. Nil when the server has it.
    public func meetingAudioProblem(_ id: String) async -> AcornError? {
        do {
            var r = try meetingAudioRequest(id)
            r.setValue("bytes=0-0", forHTTPHeaderField: "Range")
            let (data, response) = try await URLSession.shared.data(for: addressed(r))
            try Self.check(response, data: { data })
            return nil
        } catch { return AcornError.from(error) }
    }
    /// Saves the sound as a file to share. It does not go through memory: three hours are large.
    public func downloadMeetingAudio(_ id: String, name: String, contentType: String?) async throws -> URL {
        var r = try meetingAudioRequest(id, download: true)
        r.timeoutInterval = 3600
        do {
            let (temp, response) = try await URLSession.shared.download(for: addressed(r))
            defer { try? FileManager.default.removeItem(at: temp) }
            try Self.check(response, data: { (try? Data(contentsOf: temp)) ?? Data() })
            let type = response.mimeType ?? contentType ?? ""
            let end = type.contains("mpeg") ? "mp3" : type.contains("wav") ? "wav" : type.contains("ogg") ? "ogg" : type.contains("webm") ? "webm" : type.contains("flac") ? "flac" : "m4a"
            let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            let out = folder.appendingPathComponent(name + "." + end)
            try FileManager.default.moveItem(at: temp, to: out)
            return out
        } catch { throw AcornError.from(error) }
    }
    static func check(_ response: URLResponse, data: () -> Data) throws {
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        guard (200..<300).contains(http.statusCode) else { throw AcornError.answer(status: http.statusCode, body: data()) }
    }
    public func exportMeeting(_ id: String, _ format: MeetingExport) async throws -> Data {
        var r = try makeRequest(.get, path(id, "/export"), query: [URLQueryItem(name: "format", value: format.rawValue)])
        r.setValue("*/*", forHTTPHeaderField: "Accept")
        return try await raw(r)
    }

    // Coming up
    public func upcomingMeetings(refresh: Bool = false) async throws -> UpcomingMeetings {
        try await request(.get, "/api/meetings/upcoming", query: refresh ? [URLQueryItem(name: "refresh", value: "1")] : [])
    }
    public func planMeeting(_ eventId: String, _ plan: MeetingPlan, botId: String? = nil) async throws -> UpcomingMeeting {
        struct Body: Encodable { var plan: MeetingPlan; var botId: String? }
        return try await request(.put, "/api/meetings/upcoming/\(Self.esc(eventId))", body: Body(plan: plan, botId: botId))
    }

    // Settings
    public func meetingSetup() async throws -> MeetingSetup { try await request(.get, "/api/meetings/setup") }
    public func updateMeetingSettings(_ patch: MeetingSettingsPatch) async throws -> MeetingSetup { try await request(.patch, "/api/meetings/settings", body: patch) }
    public func installJoiner() async throws -> MeetingSetup { try await request(.post, "/api/meetings/joiner/install", body: Empty()) }
    public func connectJoiner(url: String, apiKey: String) async throws -> MeetingSetup {
        struct Body: Encodable { var url: String; var apiKey: String }
        return try await request(.post, "/api/meetings/joiner/connect", body: Body(url: url, apiKey: apiKey))
    }
    public func setZoomKeys(clientId: String, clientSecret: String) async throws -> MeetingSetup {
        struct Body: Encodable { var clientId: String; var clientSecret: String }
        return try await request(.post, "/api/meetings/joiner/zoom", body: Body(clientId: clientId, clientSecret: clientSecret))
    }
    public func removeJoiner() async throws { try await send(.delete, "/api/meetings/joiner") }
    public func connectCal(apiKey: String, url: String? = nil) async throws -> MeetingSetup {
        struct Body: Encodable { var apiKey: String; var url: String? }
        return try await request(.put, "/api/meetings/cal", body: Body(apiKey: apiKey, url: url))
    }
    public func disconnectCal() async throws { try await send(.delete, "/api/meetings/cal") }
    public func addCalendarFeed(url: String, name: String? = nil) async throws -> MeetingSetup {
        struct Body: Encodable { var url: String; var name: String? }
        return try await request(.post, "/api/meetings/feeds", body: Body(url: url, name: name))
    }
    public func removeCalendarFeed(_ id: String) async throws { try await send(.delete, "/api/meetings/feeds/\(Self.esc(id))") }
}

// MARK: - Upload with resume

extension APIClient {
    /// One request holds at most this much (the server takes 8 MB). Small
    /// pieces, so that the bar moves and a broken connection costs little.
    static let audioPiece = 2 << 20

    private struct Received: Decodable { var received: Int }
    private struct OffsetError: Decodable {
        struct Inner: Decodable { var code: String; var details: Received? }
        var error: Inner
    }

    /// How much of a part the server has.
    public func receivedAudio(_ id: String, part: MeetingAudioPart) async throws -> Int {
        let r: Received = try await request(.get, path(id, "/audio/\(part.rawValue)"), query: [URLQueryItem(name: "state", value: "1")])
        return r.received
    }

    /// Sends one piece. A 409 `wrong_offset` is no error: it says where to go on.
    func putAudio(_ id: String, part: MeetingAudioPart, _ bytes: Data, offset: Int, total: Int, contentType: String) async throws -> Int {
        var req = try makeRequest(.put, path(id, "/audio/\(part.rawValue)"),
                                  query: [URLQueryItem(name: "offset", value: String(offset)), URLQueryItem(name: "total", value: String(total))],
                                  body: bytes, contentType: contentType)
        req.timeoutInterval = 120
        let data: Data, response: HTTPURLResponse
        do { (data, response) = try await noting(addressed(req)) { try await transport.send($0) } } catch { throw AcornError.from(error) }
        if (200..<300).contains(response.statusCode) {
            return (try? AcornJSON.decoder.decode(Received.self, from: data))?.received ?? offset + bytes.count
        }
        if response.statusCode == 409, let e = try? AcornJSON.decoder.decode(OffsetError.self, from: data), e.error.code == "wrong_offset" {
            if let at = e.error.details?.received { return at }
            return try await receivedAudio(id, part: part)
        }
        throw AcornError.answer(status: response.statusCode, body: data)
    }

    /// Uploads a file from disk and goes on where an earlier try stopped.
    /// Without a connection it waits and tries again until the task is cancelled.
    /// - progress: 0…1
    /// - Returns: the size of the file.
    @discardableResult
    public func uploadAudio(_ id: String, part: MeetingAudioPart, file: URL, contentType: String,
                            pause: @Sendable (Int) async throws -> Void,
                            progress: @escaping @Sendable (Double) -> Void = { _ in }) async throws -> Int {
        let handle: FileHandle
        do { handle = try FileHandle(forReadingFrom: file) } catch {
            throw AcornError(code: "audio_gone", message: String(localized: "The recording isn't on this device anymore."))
        }
        defer { try? handle.close() }
        let total = Int(try handle.seekToEnd())
        guard total > 0 else { throw AcornError(code: "audio_empty", message: String(localized: "The recording is empty.")) }
        var offset = 0, failures = 0, stuck = 0, knowsOffset = false
        while !knowsOffset || offset < total {
            try Task.checkCancellation()
            do {
                if !knowsOffset {
                    // Another file of the same name was there: from the start.
                    let there = try await receivedAudio(id, part: part)
                    offset = there <= total ? there : 0
                    knowsOffset = true
                    progress(Double(offset) / Double(total))
                    continue
                }
                try handle.seek(toOffset: UInt64(offset))
                let bytes = try handle.read(upToCount: min(Self.audioPiece, total - offset)) ?? Data()
                guard !bytes.isEmpty else { throw AcornError(code: "audio_gone", message: String(localized: "The recording changed while it was sent.")) }
                let next = try await putAudio(id, part: part, bytes, offset: offset, total: total, contentType: contentType)
                // The server keeps asking for the same place: do not go round for ever.
                stuck = next == offset ? stuck + 1 : 0
                guard stuck < 4, next >= 0, next <= total else { throw AcornError(code: "wrong_offset", message: String(localized: "The server could not take the recording."), hint: String(localized: "Try again.")) }
                offset = next
                failures = 0
                progress(Double(offset) / Double(total))
            } catch {
                let e = AcornError.from(error)
                guard e.canWait else { throw e }
                failures += 1
                knowsOffset = false
                try await pause(failures)
            }
        }
        return total
    }
}
