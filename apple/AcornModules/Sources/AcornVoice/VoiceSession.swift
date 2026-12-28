import AcornSpeech
@preconcurrency import AVFoundation
import Foundation
import LiveKit
import Observation

public struct VoiceConnection: Sendable {
    public struct Join: Sendable, Equatable {
        public var url: String
        public var token: String
        public init(url: String, token: String) {
            self.url = url
            self.token = token
        }
    }

    public var join: @Sendable () async throws -> Join
    public var transcribe: @Sendable (URL) async throws -> String

    public init(join: @escaping @Sendable () async throws -> Join,
                transcribe: @escaping @Sendable (URL) async throws -> String) {
        self.join = join
        self.transcribe = transcribe
    }
}

@MainActor
@Observable
public final class VoiceSession {
    public enum State: Sendable, Equatable {
        case idle
        case preparing
        case listening
        case thinking
        case speaking
    }

    public enum InputMode: String, Sendable, CaseIterable {
        case handsFree = "hands_free"
        case nameOnly = "name_only"
        case pushToTalk = "push_to_talk"
    }

    var call = CallTranscript()
    public internal(set) var inputLevel: Double = 0
    public internal(set) var outputLevel: Double = 0
    public internal(set) var error: VoiceError?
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
    public var statusDetail: String? { call.statusDetail }
    public var partialTranscript: String { call.partialTranscript }
    public var replyText: String { call.reply?.text ?? "" }
    public var turns: [VoiceTurn] { call.turns }
    public var notice: String? { call.notice }
    public var inputMode: InputMode { call.inputMode }
    public var inConversation: Bool { call.inConversation }
    public var nameEachTime: Bool { call.nameEachTime }
    public var isTalking: Bool { call.isTalking }
    public private(set) var isOnHold = false
    public private(set) var endedOutside = false
    public var isActive: Bool { state != .idle }

    @ObservationIgnored private let connection: VoiceConnection
    @ObservationIgnored private var run = 0
    @ObservationIgnored private var room: Room?
    @ObservationIgnored private var events: RoomEvents?
    @ObservationIgnored private var agent: Participant.Identity?
    @ObservationIgnored private var transcripts = TranscriptAssembler()
    @ObservationIgnored private var meters: LevelMeters?
    @ObservationIgnored private var levelTask: Task<Void, Never>?
    @ObservationIgnored private var waitTask: Task<Void, Never>?

    public let devices: AudioDevices
    @ObservationIgnored private let callDevices: CallDevices

    @ObservationIgnored var phone: PhoneCall?
    @ObservationIgnored private let name: String
    @ObservationIgnored private let wantsPhone: @MainActor () -> Bool
    @ObservationIgnored private var isPhoneCall = false

    public init(connection: VoiceConnection, devices: AudioDevices = .shared,
                name: String = "", phone: PhoneCall? = nil, wantsPhone: @escaping @MainActor () -> Bool = { true }) {
        self.connection = connection
        self.name = name
        self.phone = devices.areMadeUp ? nil : phone
        self.wantsPhone = wantsPhone
        self.devices = devices
        callDevices = CallDevices(devices)
    }

    public func start() async {
        guard state == .idle else { return }
        run += 1
        let mine = run
        dismissError()
        endedOutside = false
        call.state = .preparing
        var entered: Room?
        func goOn(_ step: String) throws {
            guard mine == run else { throw CancellationError() }
            call.prepare(step)
        }
        do {
            try goOn(String(localized: "Asking for the microphone…"))
            do { try await devices.askForMicrophone() } catch { throw VoiceError.microphoneDenied }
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
            waitTask = Task { [weak self] in
                try? await Task.sleep(for: .seconds(20))
                guard let self, mine == self.run, self.agent == nil, self.state == .preparing else { return }
                self.fail(VoiceError.agentUnavailable)
            }
        } catch {
            if mine == run { fail(error) } else { await entered?.disconnect() }
        }
    }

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

    public func resume() { phone?.resume() }

    private func startPhoneCall() async {
        guard let phone else { return }
        guard wantsPhone() else { return phone.skip() }
        callDevices.start()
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

    public func interrupt() {
        guard state == .thinking || state == .speaking else { return }
        tell("acorn.interrupt")
    }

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

    public func endTalking() {
        guard isTalking else { return }
        call.isTalking = false
        tell("acorn.ptt.end")
    }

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
        }
        if let last, isOpen(room) { call.hear(last, fromUser: fromUser, isFinal: isFinal()) }
    }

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
