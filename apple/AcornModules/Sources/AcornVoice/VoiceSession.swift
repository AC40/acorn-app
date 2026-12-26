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

    /// State, words and mode, as the worker reports them.
    var call = CallTranscript()
    /// Microphone level 0...1.
    public internal(set) var inputLevel: Double = 0
    /// The bot's voice level 0...1.
    public internal(set) var outputLevel: Double = 0
    /// A problem that stopped the session. Show `errorDescription` + `recoverySuggestion`.
    public internal(set) var error: VoiceError?
    /// Why the last voice memo was not sent. The call goes on.
    public internal(set) var memoProblem: String?
    public private(set) var isSendingMemo = false
    public var isMuted = false {
        didSet {
            guard oldValue != isMuted else { return }
            if isMuted { inputLevel = 0 }
            if isPhoneCall { phone?.setMuted(isMuted) }
            applyMicrophone()
        }
    }

    public var state: State { call.state }
    /// Extra text for the current state, for example "Connecting…" or what the bot is doing.
    public var statusDetail: String? { call.statusDetail }
    /// What the user is saying right now (live).
    public var partialTranscript: String { call.partialTranscript }
    /// The bot's current reply, as it is spoken.
    public var replyText: String { call.reply?.text ?? "" }
    public var turns: [VoiceTurn] { call.turns }
    /// A non-blocking note from the server, for example "ElevenLabs could not speak".
    public var notice: String? { call.notice }
    public var inputMode: InputMode { call.inputMode }
    /// Only by name: the bot was called, and the two are talking now (`acorn.open`).
    public var inConversation: Bool { call.inConversation }
    /// Only by name, and the server cannot tell whom a line is for: each line needs the name.
    public var nameEachTime: Bool { call.nameEachTime }
    /// True while push-to-talk is held.
    public var isTalking: Bool { call.isTalking }
    /// Another call of the phone is first. It goes on when that one ends.
    public private(set) var isOnHold = false
    /// Ended on the Lock Screen, in the Dynamic Island or on headphones.
    public private(set) var endedOutside = false
    public var isActive: Bool { state != .idle }

    // MARK: Internals

    @ObservationIgnored private let connection: VoiceConnection
    /// Counts the starts and stops: what a call that is over still waits for
    /// must not touch the next one.
    @ObservationIgnored private var run = 0
    @ObservationIgnored private var room: Room?
    @ObservationIgnored private var events: RoomEvents?
    @ObservationIgnored private var agent: Participant.Identity?
    @ObservationIgnored private var transcripts = TranscriptAssembler()
    @ObservationIgnored private var meters: LevelMeters?
    @ObservationIgnored private var levelTask: Task<Void, Never>?
    @ObservationIgnored private var waitTask: Task<Void, Never>?

    /// The microphones and speakers, also for the menu of the call.
    public let devices: AudioDevices
    @ObservationIgnored private let callDevices: CallDevices

    /// The calls of the phone, the name a call has there, and whether the next
    /// call is to be one of them.
    @ObservationIgnored private let phone: PhoneCall?
    @ObservationIgnored private let name: String
    @ObservationIgnored private let wantsPhone: @MainActor () -> Bool
    /// The system shows this call.
    @ObservationIgnored private var isPhoneCall = false

    public init(connection: VoiceConnection, devices: AudioDevices = .shared,
                name: String = "", phone: PhoneCall? = nil, wantsPhone: @escaping @MainActor () -> Bool = { true }) {
        self.connection = connection
        self.name = name
        self.phone = phone
        self.wantsPhone = wantsPhone
        self.devices = devices
        callDevices = CallDevices(devices)
    }

    // MARK: Lifecycle

    /// Asks for the microphone, joins the room and waits for the voice worker.
    /// On failure `error` is set and the state goes back to `.idle`.
    public func start() async {
        guard state == .idle else { return }
        run += 1
        let mine = run
        dismissError()
        endedOutside = false
        call.state = .preparing
        var entered: Room?
        /// Throws when the user ended this call in the meantime.
        func goOn(_ step: String) throws {
            guard mine == run else { throw CancellationError() }
            call.prepare(step)
        }
        do {
            try goOn(String(localized: "Asking for the microphone…"))
            do { try await devices.askForMicrophone() } catch { throw VoiceError.microphoneDenied }
            // Closed during the question: no phone call may start then.
            try goOn(String(localized: "Connecting…"))
            await startPhoneCall()
            try goOn(String(localized: "Connecting…"))
            let join = try await connection.join()
            try goOn(String(localized: "Connecting…"))
            let events = RoomEvents(session: self), room = Room(delegate: events)
            entered = room
            self.events = events
            self.room = room
            try await room.registerTextStreamHandler(for: "lk.transcription") { [weak self, weak room] reader, identity in
                if let room { await self?.read(transcript: reader, from: identity, in: room) }
            }
            do {
                try await room.connect(url: join.url, token: join.token)
            } catch {
                throw VoiceError.connectionFailed(error.localizedDescription)
            }
            try goOn(String(localized: "Starting the microphone…"))
            if !isPhoneCall { callDevices.start() }
            do {
                try await room.localParticipant.setMicrophone(enabled: !isMuted)
            } catch {
                throw VoiceError.audioEngine(error.localizedDescription)
            }
            try goOn(String(localized: "Waiting for the voice…"))
            // iPhone: a microphone can be asked for only while one is open. In a
            // phone call that is when the system gives the sound.
            if !isPhoneCall { callDevices.apply() }
            startMeters()
            if let a = room.agentParticipants.values.first { agentJoined(a) }
            // The worker joins within a second; say so when it does not.
            waitTask = Task { [weak self] in
                try? await Task.sleep(for: .seconds(20))
                guard let self, mine == self.run, self.agent == nil, self.state == .preparing else { return }
                self.fail(VoiceError.agentUnavailable)
            }
        } catch {
            if mine == run { fail(error) } else { await entered?.disconnect() }
        }
    }

    /// Ends the conversation: the worker stops the bot's turn when it is still running.
    public func stop() { close(failed: false) }

    private func close(failed: Bool) {
        run += 1
        if isPhoneCall { phone?.end(failed: failed) }
        isPhoneCall = false
        isOnHold = false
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
        call.end()
        memoProblem = nil
        inputLevel = 0
        outputLevel = 0
    }

    public func toggleMute() { isMuted.toggle() }

    /// Goes on with a call that is on hold.
    public func resume() { phone?.resume() }

    /// Before the room: LiveKit may start no sound of its own in a phone call.
    private func startPhoneCall() async {
        // Checks with made-up devices never touch real ones.
        guard let phone, !devices.areMadeUp else { return }
        guard wantsPhone() else { return phone.skip() }
        callDevices.start()
        // Set first: ending the call while the system is asked must reach it.
        isPhoneCall = true
        callDevices.isPhoneCall = true
        let mine = run
        let taken = await phone.start(name: name, isMuted: isMuted) { [weak self] in self?.phoneChanged($0) }
        if !taken, mine == run { leavePhone() }
    }

    private func leavePhone() {
        isPhoneCall = false
        callDevices.isPhoneCall = false
        isOnHold = false
    }

    func phoneChanged(_ change: PhoneCall.Change) {
        switch change {
        case .muted(let on): isMuted = on
        case .held(let on):
            // The bot is not stopped: it may be at work, and what it says now
            // can be read in the chat.
            if on { endTalking() }
            isOnHold = on
        case .soundOn: callDevices.apply()
        case .soundFailed(let error): fail(VoiceError.audioEngine(error.localizedDescription))
        case .left:
            leavePhone()
            callDevices.apply()
        case .ended:
            isPhoneCall = false
            stop()
            endedOutside = true
        }
    }

    public func setInputMode(_ mode: InputMode) {
        guard mode != inputMode else { return }
        call.choose(mode)
        sendMode()
    }

    private func sendMode() {
        tell("acorn.mode", payload: #"{"mode":"\#(inputMode.rawValue)"}"#)
    }

    /// Stops the bot (speech and turn) and listens again.
    public func interrupt() {
        guard state == .thinking || state == .speaking else { return }
        tell("acorn.interrupt")
    }

    /// Push-to-talk pressed. In the other modes it interrupts the bot.
    public func beginTalking() {
        guard room != nil, state != .idle, state != .preparing else { return }
        if inputMode != .pushToTalk {
            interrupt()
            return
        }
        call.isTalking = true
        if isMuted { isMuted = false }
        tell("acorn.ptt.start")
    }

    /// Push-to-talk released: the turn ends now.
    public func endTalking() {
        guard isTalking else { return }
        call.isTalking = false
        tell("acorn.ptt.end")
    }

    /// Sends a voice memo (a sound file the user picked): the server writes it
    /// down, and the bot answers it aloud like a spoken turn.
    public func send(voiceMemo picked: URL) async {
        let mine = run
        isSendingMemo = true
        memoProblem = nil
        defer { isSendingMemo = false }
        do {
            guard let room, agent != nil else { throw VoiceError.notConnected }
            let copy = try Self.copy(picked)
            defer { try? FileManager.default.removeItem(at: copy) }
            let text = try await connection.transcribe(copy).trimmingCharacters(in: .whitespacesAndNewlines)
            guard mine == run else { return }
            guard !text.isEmpty else { throw VoiceError.nothingHeard }
            _ = try await room.localParticipant.sendText(text, for: "lk.chat")
            call.turns.append(VoiceTurn(role: .user, text: text))
        } catch {
            if mine == run { memoProblem = String(localized: "Voice memo: \(error.localizedDescription)") }
        }
    }

    /// The system lets the app read a picked file only for a moment.
    private static func copy(_ picked: URL) throws -> URL {
        let scoped = picked.startAccessingSecurityScopedResource()
        defer { if scoped { picked.stopAccessingSecurityScopedResource() } }
        let copy = FileManager.default.temporaryDirectory.appending(path: "\(UUID().uuidString)-\(picked.lastPathComponent)")
        try FileManager.default.copyItem(at: picked, to: copy)
        return copy
    }

    public func dismissError() {
        error = nil
        memoProblem = nil
        call.notice = nil
    }

    // MARK: Room events (main actor)

    /// A room that was left still reports its end.
    fileprivate func isOpen(_ room: Room) -> Bool { room === self.room }

    fileprivate func agentJoined(_ p: Participant) {
        guard p.isAgent, let id = p.identity else { return }
        agent = id
        waitTask?.cancel()
        if isPhoneCall { phone?.connected() }
        if call.join(p.attributes) != nil { sendMode() }
    }

    fileprivate func participantLeft(_ p: Participant) {
        if let id = p.identity, id == agent { fail(VoiceError.agentLeft) }
    }

    fileprivate func disconnected(_ error: LiveKitError?) {
        fail(VoiceError.connectionLost(error?.localizedDescription))
    }

    fileprivate func attributesChanged(of p: Participant) {
        guard p.isAgent else { return }
        if agent == nil { agentJoined(p) } else { call.update(p.attributes) }
    }

    private func read(transcript reader: TextStreamReader, from identity: Participant.Identity, in room: Room) async {
        func isFinal() -> Bool { reader.info.attributes["lk.transcription_final"] == "true" }
        let segment = reader.info.attributes["lk.segment_id"] ?? reader.info.id
        let fromUser = identity == room.localParticipant.identity
        var last: TranscriptAssembler.Update?
        do {
            for try await chunk in reader where !chunk.isEmpty {
                guard isOpen(room) else { return }
                let words = transcripts.add(chunk, segment: segment, stream: reader.info.id, from: identity.stringValue)
                last = words
                call.hear(words, fromUser: fromUser, isFinal: false)
            }
        } catch {
            // The stream broke off (disconnect); keep what arrived.
        }
        if let last, isOpen(room) { call.hear(last, fromUser: fromUser, isFinal: isFinal()) }
    }

    // MARK: Helpers

    /// Asks the worker to do something.
    private func tell(_ method: String, payload: String = "{}") {
        guard let room, let agent else { return }
        Task {
            do {
                _ = try await room.localParticipant.performRpc(destinationIdentity: agent, method: method, payload: payload)
            } catch {
                self.call.notice = String(localized: "The voice did not answer (\(method)).")
            }
        }
    }

    private func applyMicrophone() {
        guard let room else { return }
        let enabled = !isMuted
        Task {
            do { try await room.localParticipant.setMicrophone(enabled: enabled) } catch {
                self.call.notice = enabled ? String(localized: "The microphone could not be turned on: \(error.localizedDescription)") : String(localized: "The microphone could not be muted: \(error.localizedDescription)")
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
                guard let self, !Task.isCancelled else { return }
                let (input, output) = m.read()
                self.inputLevel = self.isMuted ? 0 : input
                self.outputLevel = output
            }
        }
    }

    private func fail(_ error: Error) {
        let voiceError = (error as? VoiceError) ?? .connectionFailed(error.localizedDescription)
        close(failed: true)
        self.error = voiceError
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
        pass(room) { $0.agentJoined(participant) }
    }

    func room(_ room: Room, participantDidDisconnect participant: RemoteParticipant) {
        pass(room) { $0.participantLeft(participant) }
    }

    func room(_ room: Room, participant: Participant, didUpdateAttributes attributes: [String: String]) {
        pass(room) { $0.attributesChanged(of: participant) }
    }

    func room(_ room: Room, didDisconnectWithError error: LiveKitError?) {
        pass(room) { $0.disconnected(error) }
    }

    private func pass(_ room: Room, _ event: @escaping @MainActor (VoiceSession) -> Void) {
        Task { @MainActor [weak self] in
            if let session = self?.session, session.isOpen(room) { event(session) }
        }
    }
}

// MARK: - Levels

/// Microphone and bot voice levels from LiveKit's audio (mic after echo
/// cancellation; all remote audio, which is the bot's voice).
@MainActor
private final class LevelMeters {
    private let input = Renderer(), output = Renderer()

    func attach() {
        AudioManager.shared.add(localAudioRenderer: input)
        AudioManager.shared.add(remoteAudioRenderer: output)
    }

    func detach() {
        AudioManager.shared.remove(localAudioRenderer: input)
        AudioManager.shared.remove(remoteAudioRenderer: output)
    }

    func read() -> (input: Double, output: Double) { (input.meter.read(), output.meter.read()) }

    private final class Renderer: NSObject, AudioRenderer, Sendable {
        let meter = Meter(curve: 1.4)
        func render(pcmBuffer: AVAudioPCMBuffer) { meter.hear(pcmBuffer) }
    }
}
