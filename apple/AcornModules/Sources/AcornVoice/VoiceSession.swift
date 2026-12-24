import AcornSpeech
@preconcurrency import AVFoundation
import Foundation
import LiveKit
import Observation

/// How a voice session reaches the server. The app fills it in from AcornKit.
public struct VoiceConnection: Sendable {
    /// Where to join: a LiveKit server address and an access token.
    public struct Join: Sendable, Equatable {
        public var url: String
        public var token: String
        public init(url: String, token: String) {
            self.url = url
            self.token = token
        }
    }

    /// Opens a voice session on the server (`POST /api/threads/{id}/voice`).
    public var join: @Sendable () async throws -> Join
    /// Turns a recording into text on the server (`POST /api/voice/transcribe`).
    public var transcribe: @Sendable (URL) async throws -> String

    public init(join: @escaping @Sendable () async throws -> Join,
                transcribe: @escaping @Sendable (URL) async throws -> String) {
        self.join = join
        self.transcribe = transcribe
    }

    /// For previews: never connects.
    public static let offline = VoiceConnection(
        join: { throw VoiceError.connectionFailed("Previews do not connect.") },
        transcribe: { _ in "" })
}

/// One line of the conversation.
public struct VoiceTurn: Identifiable, Sendable, Equatable {
    public enum Role: Sendable, Equatable { case user, bot }
    public let id: String
    public var role: Role
    public var text: String
    /// The bot was cut off by the user.
    public var interrupted: Bool

    public init(id: String = UUID().uuidString, role: Role, text: String, interrupted: Bool = false) {
        self.id = id
        self.role = role
        self.text = text
        self.interrupted = interrupted
    }
}

/// The result of a voice memo sent through `VoiceSession.send(voiceMemo:)`.
public struct VoiceExchange: Sendable, Equatable {
    public var userText: String
}

/// A voice conversation with a bot over LiveKit.
///
/// The server's voice worker joins the same room. It hears the user
/// (ElevenLabs), decides when they finished, sends the words to the bot and
/// speaks the reply; speaking over it stops it. This class only moves audio
/// (with the device's echo cancellation), shows what the worker reports and
/// sends the user's controls (interrupt, push-to-talk) as RPC.
///
/// Everything the UI needs is observable. Create one per voice-mode window.
@MainActor
@Observable
public final class VoiceSession {
    public enum State: Sendable, Equatable {
        case idle
        /// Microphone permission, connecting, waiting for the voice worker. See `statusDetail`.
        case preparing
        case listening
        case thinking
        case speaking
    }

    /// The raw values are the worker's names for them (`acorn.mode`).
    public enum InputMode: String, Sendable, CaseIterable {
        /// Turns end by themselves after a pause.
        case handsFree = "hands_free"
        /// Hears everything, answers only when it is called by name.
        case nameOnly = "name_only"
        /// The user holds a button (or Space) while talking.
        case pushToTalk = "push_to_talk"
    }

    // MARK: Observable state

    public private(set) var state: State = .idle
    /// Extra text for the current state, for example "Connecting…" or what the bot is doing.
    public private(set) var statusDetail: String?
    /// Microphone level 0...1.
    public private(set) var inputLevel: Double = 0
    /// The bot's voice level 0...1.
    public private(set) var outputLevel: Double = 0
    /// What the user is saying right now (live).
    public private(set) var partialTranscript = ""
    /// The bot's current reply, as it is spoken.
    public private(set) var replyText = ""
    public private(set) var turns: [VoiceTurn] = []
    /// A problem that stopped the session. Show `errorDescription` + `recoverySuggestion`.
    public private(set) var error: VoiceError?
    /// A non-blocking note from the server, for example "ElevenLabs could not speak".
    public private(set) var notice: String?
    public private(set) var inputMode: InputMode
    /// Only by name: the bot was called, and the two are talking now (`acorn.open`).
    public private(set) var inConversation = false
    /// Only by name, and the server cannot tell whom a line is for: each line needs the name.
    public private(set) var nameEachTime = false
    /// True while push-to-talk is held.
    public private(set) var isTalking = false
    public var isMuted = false {
        didSet {
            guard oldValue != isMuted else { return }
            if isMuted { inputLevel = 0 }
            applyMicrophone()
        }
    }

    public var isActive: Bool { state != .idle }

    /// Called with each finished user utterance.
    public var onUserUtterance: ((String) -> Void)?

    // MARK: Internals

    @ObservationIgnored private let connection: VoiceConnection
    @ObservationIgnored private var room: Room?
    @ObservationIgnored private var events: RoomEvents?
    @ObservationIgnored private var agent: Participant.Identity?
    @ObservationIgnored private var transcripts = TranscriptAssembler()
    @ObservationIgnored private var meters: LevelMeters?
    @ObservationIgnored private var levelTask: Task<Void, Never>?
    @ObservationIgnored private var waitTask: Task<Void, Never>?
    @ObservationIgnored private var stopping = false
    @ObservationIgnored private var activity = ""
    @ObservationIgnored private var agentState: AgentState?
    @ObservationIgnored private var replySegment: String?
    /// The mode of this call, chosen here or by asking the bot. A new
    /// connection starts in the one of the settings and gets this one again.
    @ObservationIgnored private var chosenMode: InputMode?

    /// The microphones and speakers, also for the menu of the call.
    public let devices: AudioDevices
    @ObservationIgnored private let callDevices: CallDevices

    public init(connection: VoiceConnection, inputMode: InputMode = .handsFree, devices: AudioDevices? = nil) {
        self.connection = connection
        self.devices = devices ?? .shared
        callDevices = CallDevices(self.devices)
        self.inputMode = inputMode
        if inputMode != .handsFree { chosenMode = inputMode }
    }

    // MARK: Lifecycle

    /// Asks for the microphone, joins the room and waits for the voice worker.
    /// On failure `error` is set and the state goes back to `.idle`.
    public func start() async {
        guard state == .idle else { return }
        error = nil
        notice = nil
        stopping = false
        state = .preparing
        do {
            statusDetail = "Asking for the microphone…"
            try await VoicePermissions.requestMicrophone()
            statusDetail = "Connecting…"
            let join = try await connection.join()
            if stopping { return }
            let events = RoomEvents(session: self)
            let room = Room(delegate: events)
            self.events = events
            self.room = room
            try await room.registerTextStreamHandler(for: "lk.transcription") { [weak self] reader, identity in
                await self?.read(transcript: reader, from: identity)
            }
            do {
                try await room.connect(url: join.url, token: join.token)
            } catch {
                throw VoiceError.connectionFailed(error.localizedDescription)
            }
            if stopping { return }
            statusDetail = "Starting the microphone…"
            callDevices.start()
            do {
                try await room.localParticipant.setMicrophone(enabled: !isMuted)
            } catch {
                throw VoiceError.audioEngine(error.localizedDescription)
            }
            // iPhone: a microphone can be asked for only while one is open.
            callDevices.apply()
            startMeters()
            statusDetail = "Waiting for the voice…"
            if let a = room.agentParticipants.values.first { agentJoined(a) }
            // The worker joins within a second; say so when it does not.
            waitTask = Task { [weak self] in
                try? await Task.sleep(for: .seconds(20))
                guard let self, !Task.isCancelled, self.agent == nil, self.state == .preparing else { return }
                self.fail(VoiceError.agentUnavailable)
            }
        } catch {
            fail(error)
        }
    }

    /// Ends the conversation: the worker stops the bot's turn when it is still running.
    public func stop() {
        stopping = true
        waitTask?.cancel()
        levelTask?.cancel()
        callDevices.stop()
        meters?.detach()
        meters = nil
        if let room {
            Task { await room.disconnect() }
        }
        room = nil
        events = nil
        agent = nil
        agentState = nil
        if !replyText.isEmpty, state == .speaking || state == .thinking {
            recordReply(replyText, interrupted: true)
        }
        replyText = ""
        replySegment = nil
        partialTranscript = ""
        isTalking = false
        inputLevel = 0
        outputLevel = 0
        statusDetail = nil
        state = .idle
    }

    public func toggleMute() { isMuted.toggle() }

    public func setInputMode(_ mode: InputMode) {
        guard mode != inputMode else { return }
        inputMode = mode
        chosenMode = mode
        isTalking = false
        partialTranscript = ""
        sendMode()
    }

    private func sendMode() {
        call("acorn.mode", payload: #"{"mode":"\#(inputMode.rawValue)"}"#)
    }

    /// Stops the bot (speech and turn) and listens again.
    public func interrupt() {
        guard state == .thinking || state == .speaking else { return }
        call("acorn.interrupt")
    }

    /// Push-to-talk pressed. In the other modes it interrupts the bot.
    public func beginTalking() {
        guard room != nil, state != .idle, state != .preparing else { return }
        if inputMode != .pushToTalk {
            interrupt()
            return
        }
        isTalking = true
        if isMuted { isMuted = false }
        call("acorn.ptt.start")
    }

    /// Push-to-talk released: the turn ends now.
    public func endTalking() {
        guard isTalking else { return }
        isTalking = false
        call("acorn.ptt.end")
    }

    /// Sends a recorded voice memo: the server writes it down, and the bot
    /// answers it aloud like a spoken turn.
    public func send(voiceMemo url: URL) async throws -> VoiceExchange {
        guard let room, agent != nil else { throw VoiceError.notConnected }
        let text: String
        do {
            text = try await connection.transcribe(url).trimmingCharacters(in: .whitespacesAndNewlines)
        } catch let error as VoiceError {
            throw error
        } catch {
            throw VoiceError.audioFileUnreadable(path: url.lastPathComponent, detail: error.localizedDescription)
        }
        guard !text.isEmpty else { throw VoiceError.nothingHeard }
        _ = try await room.localParticipant.sendText(text, for: "lk.chat")
        turns.append(VoiceTurn(role: .user, text: text))
        onUserUtterance?(text)
        return VoiceExchange(userText: text)
    }

    public func dismissError() {
        error = nil
        notice = nil
    }

    // MARK: Room events (main actor)

    fileprivate func agentJoined(_ p: Participant) {
        guard p.isAgent, let id = p.identity else { return }
        agent = id
        waitTask?.cancel()
        let chosen = chosenMode
        update(attributes: p.attributes, of: p)
        // The worker starts in the mode of the settings; keep the choice of this call.
        if let chosen {
            inputMode = chosen
            chosenMode = chosen
            sendMode()
        }
    }

    fileprivate func participantLeft(_ p: Participant) {
        guard let id = p.identity, id == agent, !stopping else { return }
        fail(VoiceError.agentLeft)
    }

    fileprivate func disconnected(_ error: LiveKitError?) {
        guard !stopping, state != .idle else { return }
        fail(VoiceError.connectionLost(error?.localizedDescription))
    }

    fileprivate func update(attributes: [String: String], of p: Participant) {
        guard p.isAgent else { return }
        if agent == nil { agentJoined(p); return }
        let all = p.attributes
        if let s = all["lk.agent.state"], let st = AgentState(rawValue: s) { apply(agentState: st) }
        activity = all["acorn.activity"] ?? ""
        let err = all["acorn.error"] ?? ""
        notice = err.isEmpty ? nil : err
        inConversation = all["acorn.open"] == "1"
        nameEachTime = all["acorn.open"] == "never"
        if let mode = all["acorn.mode"].flatMap(InputMode.init), mode != inputMode, !isTalking {
            inputMode = mode
            chosenMode = mode
        }
        refreshDetail()
    }

    private func apply(agentState st: AgentState) {
        let old = agentState
        agentState = st
        switch st {
        case .idle, .initializing:
            if state != .preparing { state = .preparing }
        case .listening:
            if old == .speaking || old == .thinking, !replyText.isEmpty {
                // Back to listening before the reply's final transcript: the user cut it off.
                recordReply(replyText, interrupted: true)
                replyText = ""
                replySegment = nil
            }
            state = .listening
        case .thinking:
            state = .thinking
            replyText = ""
            replySegment = nil
        case .speaking:
            state = .speaking
        }
    }

    private func refreshDetail() {
        switch state {
        // The bot can work in the background while the call goes on.
        case .thinking, .listening: statusDetail = activity.isEmpty ? nil : activity
        case .preparing: break
        default: statusDetail = nil
        }
    }

    private func read(transcript reader: TextStreamReader, from identity: Participant.Identity) async {
        let attrs = reader.info.attributes
        let segment = attrs["lk.segment_id"] ?? reader.info.id
        let isFinal = attrs["lk.transcription_final"] == "true"
        let fromUser = identity == room?.localParticipant.identity
        var last: TranscriptAssembler.Update?
        do {
            for try await chunk in reader where !chunk.isEmpty {
                let u = transcripts.add(chunk, segment: segment, stream: reader.info.id, from: identity.stringValue, isFinal: isFinal)
                last = u
                show(u, fromUser: fromUser, final: false)
            }
        } catch {
            // The stream broke off (disconnect); keep what arrived.
        }
        if let last {
            show(last, fromUser: fromUser, final: isFinal || reader.info.attributes["lk.transcription_final"] == "true")
        }
    }

    private func show(_ u: TranscriptAssembler.Update, fromUser: Bool, final: Bool) {
        let text = u.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if fromUser {
            if final {
                partialTranscript = ""
                guard !text.isEmpty else { return }
                turns.append(VoiceTurn(id: u.segment, role: .user, text: text))
                onUserUtterance?(text)
            } else {
                partialTranscript = text
            }
        } else {
            replySegment = u.segment
            replyText = text
            if final {
                recordReply(text, interrupted: false)
                if state != .speaking && state != .thinking { replyText = "" }
            }
        }
    }

    private func recordReply(_ text: String, interrupted: Bool) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { return }
        if let i = turns.lastIndex(where: { $0.role == .bot }), i == turns.count - 1, turns[i].text == t || t.hasPrefix(turns[i].text) {
            turns[i].text = t
            turns[i].interrupted = turns[i].interrupted || interrupted
        } else {
            turns.append(VoiceTurn(role: .bot, text: t, interrupted: interrupted))
        }
    }

    // MARK: Helpers

    private func call(_ method: String, payload: String = "{}") {
        guard let room, let agent else { return }
        Task {
            do {
                _ = try await room.localParticipant.performRpc(destinationIdentity: agent, method: method, payload: payload)
            } catch {
                self.notice = "The voice did not answer (\(method))."
            }
        }
    }

    private func applyMicrophone() {
        guard let room else { return }
        let enabled = !isMuted
        Task {
            do { try await room.localParticipant.setMicrophone(enabled: enabled) } catch {
                self.notice = "The microphone could not be \(enabled ? "turned on" : "muted"): \(error.localizedDescription)"
            }
        }
    }

    private func startMeters() {
        let m = LevelMeters()
        m.attach()
        meters = m
        levelTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(33))
                guard let self else { return }
                let (input, output) = m.read()
                self.inputLevel = self.isMuted ? 0 : input
                self.outputLevel = output
            }
        }
    }

    private func fail(_ error: Error) {
        let voiceError = (error as? VoiceError) ?? .connectionFailed(error.localizedDescription)
        stop()
        self.error = voiceError
    }

    // MARK: Previews

    func applyPreview(state: State, partialTranscript: String, replyText: String, turns: [VoiceTurn],
                      inputLevel: Double, outputLevel: Double, isMuted: Bool, isTalking: Bool,
                      error: VoiceError?, statusDetail: String?, inConversation: Bool = false, nameEachTime: Bool = false) {
        self.state = state
        self.inConversation = inConversation
        self.nameEachTime = nameEachTime
        self.partialTranscript = partialTranscript
        self.replyText = replyText
        self.turns = turns
        self.inputLevel = inputLevel
        self.outputLevel = outputLevel
        self.isMuted = isMuted
        self.isTalking = isTalking
        self.error = error
        self.statusDetail = statusDetail
    }
}

// MARK: - Room delegate

/// Forwards LiveKit's room events (any thread) to the session (main actor).
private final class RoomEvents: NSObject, RoomDelegate, @unchecked Sendable {
    weak var session: VoiceSession?

    @MainActor init(session: VoiceSession) {
        self.session = session
    }

    func room(_ room: Room, participantDidConnect participant: RemoteParticipant) {
        Task { @MainActor [weak self] in
            if participant.isAgent { self?.session?.agentJoined(participant) }
        }
    }

    func room(_ room: Room, participantDidDisconnect participant: RemoteParticipant) {
        Task { @MainActor [weak self] in self?.session?.participantLeft(participant) }
    }

    func room(_ room: Room, participant: Participant, didUpdateAttributes attributes: [String: String]) {
        Task { @MainActor [weak self] in self?.session?.update(attributes: attributes, of: participant) }
    }

    func room(_ room: Room, didDisconnectWithError error: LiveKitError?) {
        Task { @MainActor [weak self] in self?.session?.disconnected(error) }
    }
}

// MARK: - Levels

/// Microphone and bot voice levels from LiveKit's audio (mic after echo
/// cancellation; all remote audio, which is the bot's voice).
final class LevelMeters: @unchecked Sendable {
    private let lock = NSLock()
    private var input: Double = 0
    private var output: Double = 0
    private lazy var inputRenderer = Renderer { [weak self] v in self?.set(input: v) }
    private lazy var outputRenderer = Renderer { [weak self] v in self?.set(output: v) }

    func attach() {
        AudioManager.shared.add(localAudioRenderer: inputRenderer)
        AudioManager.shared.add(remoteAudioRenderer: outputRenderer)
    }

    func detach() {
        AudioManager.shared.remove(localAudioRenderer: inputRenderer)
        AudioManager.shared.remove(remoteAudioRenderer: outputRenderer)
    }

    /// The latest levels; they decay when no audio comes.
    func read() -> (Double, Double) {
        lock.lock()
        defer { lock.unlock() }
        let r = (input, output)
        input *= 0.85
        output *= 0.85
        return r
    }

    private func set(input v: Double) {
        lock.lock()
        input = max(v, input * 0.7)
        lock.unlock()
    }

    private func set(output v: Double) {
        lock.lock()
        output = max(v, output * 0.7)
        lock.unlock()
    }

    final class Renderer: NSObject, AudioRenderer, @unchecked Sendable {
        let onLevel: @Sendable (Double) -> Void
        init(onLevel: @escaping @Sendable (Double) -> Void) { self.onLevel = onLevel }
        func render(pcmBuffer: AVAudioPCMBuffer) {
            onLevel(VoiceLevel.normalized(VoiceLevel.rmsDecibels(pcmBuffer)))
        }
    }
}

// MARK: - Transcripts

/// Puts LiveKit's transcript streams back together: chunks of one stream
/// append; a new stream for the same segment replaces the text (interim
/// results); a new segment from the same speaker starts fresh.
struct TranscriptAssembler {
    struct Update: Equatable {
        var segment: String
        var text: String
    }

    private struct Key: Hashable {
        var segment: String
        var speaker: String
    }

    private var texts: [Key: (stream: String, text: String)] = [:]

    mutating func add(_ chunk: String, segment: String, stream: String, from speaker: String, isFinal: Bool) -> Update {
        let key = Key(segment: segment, speaker: speaker)
        var text = chunk
        if let cur = texts[key] {
            text = cur.stream == stream ? cur.text + chunk : chunk
        } else {
            texts = texts.filter { $0.key.speaker != speaker }
        }
        texts[key] = (stream, text)
        return Update(segment: segment, text: text)
    }
}
