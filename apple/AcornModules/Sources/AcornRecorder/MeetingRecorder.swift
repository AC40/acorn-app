import Foundation
import Observation
#if os(macOS)
import AppKit
#endif

/// Records a call on the Mac or a talk in a room, one at a time.
///
/// ```swift
/// let recorder = MeetingRecorder()
/// try await recorder.start(RecordingRequest(id: meeting.id, kind: .call(.app("us.zoom.xos"))))
/// for await event in recorder.events() { … }        // lines, notices, state
/// let files = try await recorder.stop()              // .m4a files to send
/// recorder.remove(files.id)                          // when the server has them
/// ```
@MainActor
@Observable
public final class MeetingRecorder {
    public private(set) var state: RecorderState = .idle
    /// The recording that is open.
    public private(set) var request: RecordingRequest?
    public private(set) var startedAt: Date?
    /// Changes about ten times a second while it records. Views are not told
    /// (`@ObservationIgnored`): the meter reads it when it draws.
    @ObservationIgnored public private(set) var levels = RecorderLevels()
    /// The microphone is muted at the device. nil: the system does not know.
    /// A mute button inside a call app is not told to other apps.
    public private(set) var isMuted: Bool?
    /// The microphone in use, by name, once it changed.
    public private(set) var microphoneName: String?
    /// What the user should know now.
    public private(set) var notices: [RecorderNotice] = []
    /// The live transcript so far, in the order of time.
    public private(set) var segments: [TranscriptSegment] = []

    @ObservationIgnored public let store: RecordingStore
    @ObservationIgnored private let hardware: any RecordingHardware
    @ObservationIgnored private let freeBytes: @MainActor (URL) -> Int64
    @ObservationIgnored private var session: RecordingSession?
    @ObservationIgnored private var transcript: LiveTranscript?
    @ObservationIgnored private var microphone: (any SoundSource)?
    @ObservationIgnored private var callSound: (any SoundSource)?
    @ObservationIgnored private var beat: Task<Void, Never>?
    @ObservationIgnored private var preparing: Task<Void, Never>?
    @ObservationIgnored private var listeners: [UUID: AsyncStream<RecorderEvent>.Continuation] = [:]
    @ObservationIgnored private var judge = SilenceJudge()
    @ObservationIgnored private var soundPermission = RecorderPermission.unknown
    @ObservationIgnored private var tried: [SoundOrigin: Double] = [:]
    @ObservationIgnored private var resumedAt = 0.0
    @ObservationIgnored private var tokens: [any NSObjectProtocol] = []
    /// Start, pause, resume and stop wait for each other.
    @ObservationIgnored private var isChanging = false
    /// Keeps the Mac from falling asleep by itself in the middle of a talk.
    @ObservationIgnored private var awake: (any NSObjectProtocol)?
    @ObservationIgnored private var beats = 0
    @ObservationIgnored private var ending: Task<FinishedRecording, any Error>?

    /// Free space to start with, and the space at which it stops by itself: the
    /// .m4a files still need room.
    static let needToStart: Int64 = 500_000_000
    static let warnBelow: Int64 = 400_000_000
    static let stopBelow: Int64 = 150_000_000

    /// The recorder of the app.
    public convenience init(store: RecordingStore = .standard) {
        self.init(store: store, standIn: RecorderStandIn.fromEnvironment)
    }

    /// With sound from files instead of the devices (tests, pictures of the app).
    public convenience init(store: RecordingStore, standIn: RecorderStandIn?) {
        if let standIn {
            self.init(store: store, hardware: StandInHardware(standIn), freeBytes: { url in standIn.free ?? FileCare.free(at: url) })
        } else {
            self.init(store: store, hardware: SystemHardware(), freeBytes: { FileCare.free(at: $0) })
        }
    }

    init(store: RecordingStore, hardware: any RecordingHardware, freeBytes: @escaping @MainActor (URL) -> Int64) {
        self.store = store
        self.hardware = hardware
        self.freeBytes = freeBytes
    }

    // MARK: What the app reads

    /// State, lines and notices as they come. Each call makes a stream of its own.
    public func events() -> AsyncStream<RecorderEvent> {
        let id = UUID()
        let (stream, out) = AsyncStream<RecorderEvent>.makeStream(bufferingPolicy: .bufferingNewest(1000))
        listeners[id] = out
        out.onTermination = { [weak self] _ in Task { @MainActor in self?.listeners[id] = nil } }
        return stream
    }

    /// The recorded time, without pauses.
    public var elapsed: Duration { .seconds(session?.seconds(now: hardware.clock.now()) ?? 0) }

    /// Recordings that Acorn did not get to finish, or did not send. Not the
    /// one that is open now.
    public func unfinished() -> [StoredRecording] {
        let open = session == nil ? nil : request?.id
        return store.all().filter { $0.id != open }
    }

    /// Makes the files of a recording that was cut off (also: gives them again).
    public func finish(_ id: String) async throws -> FinishedRecording {
        if session != nil, request?.id == id { throw RecorderProblem.busy }
        return try await store.finish(id)
    }

    /// Deletes a recording from this device: the server has it, or nobody wants it.
    public func remove(_ id: String) {
        if session != nil, request?.id == id { return }
        store.remove(id)
    }

    /// The language the live transcript would use here.
    public static func liveLanguage(_ wanted: Locale? = nil) async -> LiveLanguage { await LiveTranscript.language(wanted) }
    /// Downloads Apple's model of a language (`liveLanguage` said it needs that).
    public static func download(_ language: Locale) async throws { try await LiveTranscript.install(language) }

    // MARK: Start

    /// Starts. Asks for permissions that nobody was asked for yet. Throws a
    /// `RecorderProblem`, and then `state` is `failed` with the same.
    public func start(_ request: RecordingRequest) async throws {
        guard session == nil, !isChanging, state != .finishing else { throw RecorderProblem.busy }
        isChanging = true
        defer { isChanging = false }
        notices = []
        segments = []
        levels = RecorderLevels()
        isMuted = nil
        microphoneName = nil
        judge = SilenceJudge()
        tried = [:]
        self.request = request
        do { try await open(request) } catch {
            microphone?.stop()
            callSound?.stop()
            (microphone, callSound) = (nil, nil)
            if let session { await session.drop(); self.session = nil; store.remove(request.id) }
            transcript = nil
            self.request = nil
            let p = error as? RecorderProblem ?? .microphoneFailed(error.localizedDescription)
            become(.failed(p))
            throw p
        }
    }

    private func open(_ request: RecordingRequest) async throws {
        become(.askingPermission)
        var sound: CallSound?
        if case .call(let s) = request.kind { sound = s }
        #if os(iOS)
        if sound != nil, hardware is SystemHardware { throw RecorderProblem.onlyOnMac }
        #endif
        let mic = await hardware.microphonePermission(ask: true)
        if mic != .denied { microphone = hardware.microphone(request.microphone, for: sound) }
        if let sound {
            soundPermission = await hardware.soundPermission(ask: true)
            // One of both is worth recording; without any there is nothing.
            if mic == .denied, soundPermission == .denied { throw RecorderProblem.soundDenied }
            if mic == .denied { tell(.microphoneRefused, .microphoneDenied) }
            if soundPermission != .denied { callSound = try hardware.callSound(sound) }
        } else if mic == .denied { throw RecorderProblem.microphoneDenied }

        try? FileManager.default.createDirectory(at: store.directory, withIntermediateDirectories: true)
        if freeBytes(store.directory) < Self.needToStart { throw RecorderProblem.diskFull }

        let started = Date()
        if request.liveTranscript { await prepareTranscript(request) }
        let session = try RecordingSession(id: request.id, startedAt: started, room: request.kind == .room, info: request.info, store: store, transcript: transcript) { [weak self] l in
            Task { @MainActor in self?.show(l) }
        } onProblem: { [weak self] p in
            Task { @MainActor in self?.diskFailed(p) }
        }
        self.session = session
        startedAt = started
        // From here on both devices are at their place on the same clock.
        session.begin(at: hardware.clock.now())
        resumedAt = hardware.clock.now()
        if let microphone { try listen(microphone, .me) }
        if let callSound {
            do { try listen(callSound, .others) } catch {
                // The user's own words are worth keeping. It is tried again.
                tell(.soundLost, error as? RecorderProblem ?? .soundFailed(error.localizedDescription))
                if microphone == nil { throw error }
            }
        }
        if soundPermission == .denied, sound != nil { tell(.soundRefused, .soundDenied) }
        become(.recording)
        watchSleep()
        beat = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(500), tolerance: .milliseconds(100))
                await self?.tick()
            }
        }
    }

    private func listen(_ source: any SoundSource, _ origin: SoundOrigin) throws {
        guard let session else { return }
        let now = hardware.clock.now
        try source.start { s in session.push(s, from: origin, now: now()) } news: { [weak self] n in
            Task { @MainActor in self?.hear(n, origin) }
        }
    }

    /// The recording does not wait for the recognition: it gets ready beside it.
    private func prepareTranscript(_ request: RecordingRequest) async {
        switch await LiveTranscript.language(request.language) {
        case .ready(let locale):
            let t = LiveTranscript(locale: locale, room: request.kind == .room) { [weak self] s in
                Task { @MainActor in self?.show(s) }
            } onProblem: { [weak self] detail in
                Task { @MainActor in self?.noTranscript("The live transcript stopped. (\(detail))") }
            }
            transcript = t
            preparing = Task { [weak self] in
                do { try await t.start() } catch { self?.noTranscript("The live transcript could not start. (\(error.localizedDescription))") }
            }
        case .needsDownload(let l):
            noTranscript("There is no live transcript: \(Self.name(l)) is not downloaded on this device.")
        case .unsupported:
            noTranscript("There is no live transcript: this device can't write down \(Self.name(request.language ?? Locale.current)).")
        }
    }

    private static func name(_ l: Locale) -> String { Locale(identifier: "en").localizedString(forIdentifier: l.identifier) ?? l.identifier }

    private func noTranscript(_ text: String) {
        tell(RecorderNotice(kind: .noTranscript, text: text, hint: "The recording goes on. The full transcript is made afterwards."))
    }

    // MARK: Pause and go on

    public func pause() async { await pause(.user) }

    private func pause(_ reason: PauseReason) async {
        guard state == .recording, let session, !isChanging else { return }
        isChanging = true
        defer { isChanging = false }
        let now = hardware.clock.now()
        become(.paused(reason))
        await session.pause(at: now, reason: reason, clock: hardware.clock)
        // After an interruption the microphone is closed already, and it still
        // has to tell when the phone call is over.
        if reason != .interrupted { microphone?.stop() }
        callSound?.stop()
        levels = RecorderLevels()
    }

    /// Goes on after a pause of any kind.
    public func resume() async throws {
        guard case .paused = state, let session, !isChanging else { return }
        isChanging = true
        defer { isChanging = false }
        let now = hardware.clock.now()
        session.begin(at: now)
        resumedAt = now
        do {
            if let microphone { try listen(microphone, .me) }
        } catch {
            // Still a pause; the user or the end of the phone call tries again.
            await session.pause(at: now, reason: .interrupted, clock: hardware.clock)
            throw error
        }
        if let callSound { do { try listen(callSound, .others) } catch { tell(.soundLost, error as? RecorderProblem ?? .soundFailed("")) } }
        end(.interrupted)
        become(.recording)
    }

    // MARK: Stop

    /// Stops and makes the files. When that fails (a full disk) the sound is
    /// still there: `finish(id)` tries again.
    @discardableResult
    public func stop() async throws -> FinishedRecording {
        if let ending { return try await ending.value }
        guard state.isActive, session != nil, let id = request?.id else { throw RecorderProblem.notRecording }
        let task = Task { try await close(id) }
        ending = task
        defer { ending = nil }
        return try await task.value
    }

    private func close(_ id: String) async throws -> FinishedRecording {
        let now = hardware.clock.now()
        while isChanging { try? await Task.sleep(for: .milliseconds(20)) }
        become(.finishing)
        beat?.cancel()
        preparing?.cancel()
        var problem: RecorderProblem?
        do { try await session?.end(at: now, clock: hardware.clock) } catch { problem = .disk(error) }
        letGo()
        // Lines that were just written reach the app and the file first.
        await Task.yield()
        do {
            let done = try await store.finish(id)
            clear()
            become(.idle)
            send(.finished(done))
            return done
        } catch {
            clear()
            let p = problem ?? .disk(error)
            become(.failed(p))
            throw p
        }
    }

    /// Stops and deletes what was recorded.
    public func discard() async {
        guard state.isActive, ending == nil, let id = request?.id else { return }
        while isChanging { try? await Task.sleep(for: .milliseconds(20)) }
        isChanging = true
        defer { isChanging = false }
        beat?.cancel()
        preparing?.cancel()
        letGo()
        await session?.drop()
        clear()
        store.remove(id)
        become(.idle)
    }

    /// Back to `idle` after `failed`.
    public func dismissProblem() { if case .failed = state { become(.idle) } }

    private func letGo() {
        microphone?.stop()
        callSound?.stop()
        (microphone, callSound) = (nil, nil)
        #if os(macOS)
        for t in tokens { NSWorkspace.shared.notificationCenter.removeObserver(t) }
        #endif
        tokens = []
        levels = RecorderLevels()
    }

    private func clear() {
        session = nil
        transcript = nil
        request = nil
        startedAt = nil
    }

    // MARK: What the devices say

    private func hear(_ news: SourceNews, _ origin: SoundOrigin) {
        guard state.isActive else { return }
        switch news {
        case .device(let name):
            microphoneName = name
            end(.microphoneLost)
            tell(RecorderNotice(kind: .microphoneChanged, text: "Acorn records with \(name.isEmpty ? "another microphone" : name) now."))
        case .muted(let m): isMuted = m
        case .interrupted:
            guard state == .recording else { return }
            tell(RecorderNotice(kind: .interrupted, text: "The recording is paused: something else uses the microphone.", hint: "It goes on by itself afterwards. If not, tap Resume."))
            Task { await pause(.interrupted) }
        case .interruptionOver:
            Task {
                // The pause may still be on its way.
                while isChanging { try? await Task.sleep(for: .milliseconds(20)) }
                if state == .paused(.interrupted) { try? await resume() }
            }
        case .lost:
            if origin == .me {
                tell(RecorderNotice(kind: .microphoneLost, text: "The microphone is gone.", hint: callSound == nil ? "Connect one, and the recording goes on." : "The call is still recorded. Connect one, and you are heard again."))
            }
        case .appQuit: tell(RecorderNotice(kind: .callAppQuit, text: "The app of the call was closed.", hint: "Stop the recording if the call is over."))
        case .appBack: end(.callAppQuit)
        }
    }

    /// Twice a second.
    private func tick() async {
        guard state == .recording, let session, !isChanging else { return }
        let now = hardware.clock.now()
        session.tick(now: now)

        let free = freeBytes(store.directory)
        if free < Self.stopBelow { return diskFailed(.diskFull) }
        if free < Self.warnBelow {
            if !notices.contains(where: { $0.kind == .diskLow }) {
                tell(RecorderNotice(kind: .diskLow, text: "The disk is almost full.", hint: "The recording stops soon. Delete some files to go on."))
            }
        } else { end(.diskLow) }

        // A device that says nothing for three seconds is opened again, with
        // more patience each time.
        for (source, origin) in [(microphone, SoundOrigin.me), (callSound, .others)] {
            guard let source else { continue }
            if source.health.waiting { continue }
            if let last = session.lastSound(from: origin), now - last < 3 {
                tried[origin] = nil
                if origin == .me { end(.microphoneLost) } else { end(.soundLost) }
                continue
            }
            let since = max(session.lastSound(from: origin) ?? 0, resumedAt, tried[origin] ?? 0)
            guard now - since >= 3 else { continue }
            tried[origin] = now
            do { try source.restart() } catch {
                if origin == .me { hear(.lost, .me) } else { tell(.soundLost, error as? RecorderProblem ?? .soundFailed("")) }
            }
        }

        // The user allowed it in the meantime.
        beats += 1
        if callSound == nil, case .call(let sound) = request?.kind, beats % 6 == 0, await hardware.soundPermission(ask: false) == .granted, state == .recording, !isChanging {
            soundPermission = .granted
            if let source = try? hardware.callSound(sound) {
                callSound = source
                try? listen(source, .others)
                end(.soundRefused)
            }
        }

        if let callSound {
            if soundPermission != .granted { soundPermission = await hardware.soundPermission(ask: false) }
            switch judge.judge(callSound.health, permission: soundPermission, seconds: 0.5 * hardware.speed) {
            case .fine: end(.soundRefused); end(.soundSilent)
            case .refused: tell(.soundRefused, .soundDenied)
            case .suspicious:
                tell(RecorderNotice(kind: .soundSilent, text: "Acorn hears only silence from the call.", hint: "If people are talking, allow Acorn in System Settings › Privacy & Security › Screen & System Audio Recording, then stop and start the recording.", settingsURL: RecorderProblem.soundDenied.settingsURL))
            }
        }
    }

    private func diskFailed(_ p: RecorderProblem) {
        guard state.isActive, ending == nil else { return }
        tell(RecorderNotice(kind: .stoppedDiskFull, text: p == .diskFull ? "The recording stopped: the disk is full." : "The recording stopped: it could not be saved.", hint: "What was recorded until now is kept."))
        Task { _ = try? await stop() }
    }

    private func watchSleep() {
        #if os(macOS)
        let c = NSWorkspace.shared.notificationCenter
        tokens = [
            c.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { _ = Task { await self?.pause(.sleep) } }
            },
            c.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.woke() }
            },
        ]
        #endif
    }

    /// The devices need a moment after the Mac woke up.
    func woke() {
        Task {
            for wait in [0.5, 2, 5] {
                try? await Task.sleep(for: .seconds(wait))
                while isChanging { try? await Task.sleep(for: .milliseconds(20)) }
                guard state == .paused(.sleep) || state == .paused(.interrupted) else { return }
                do { try await resume(); return } catch { continue }
            }
        }
    }

    /// For tests.
    func sleep() async { await pause(.sleep) }

    // MARK: Telling

    private func show(_ l: RecorderLevels) { if state == .recording { levels = l } }

    private func show(_ new: [TranscriptSegment]) {
        for s in new {
            if let i = segments.lastIndex(where: { $0.key == s.key }) { segments.remove(at: i) }
            if s.text.isEmpty { continue }
            let at = (segments.lastIndex { $0.startMs <= s.startMs } ?? -1) + 1
            segments.insert(s, at: at)
        }
        send(.segments(new))
    }

    private func become(_ s: RecorderState) {
        guard state != s else { return }
        state = s
        #if os(macOS)
        if s == .recording || s == .finishing {
            awake = awake ?? ProcessInfo.processInfo.beginActivity(options: [.userInitiated, .idleSystemSleepDisabled], reason: "Recording a meeting")
        } else if let a = awake {
            ProcessInfo.processInfo.endActivity(a)
            awake = nil
        }
        #endif
        send(.state(s))
    }

    private func tell(_ kind: RecorderNotice.Kind, _ p: RecorderProblem) {
        tell(RecorderNotice(kind: kind, text: p.errorDescription ?? "", hint: p.recoverySuggestion, settingsURL: p.settingsURL))
    }

    private func tell(_ n: RecorderNotice) {
        if notices.contains(n) { return }
        notices.removeAll { $0.kind == n.kind }
        notices.append(n)
        send(.notice(n))
    }

    private func end(_ kind: RecorderNotice.Kind) {
        guard notices.contains(where: { $0.kind == kind }) else { return }
        notices.removeAll { $0.kind == kind }
        send(.noticeOver(kind))
    }

    /// The user has read it.
    public func dismiss(_ kind: RecorderNotice.Kind) { end(kind) }

    private func send(_ e: RecorderEvent) { for l in listeners.values { l.yield(e) } }
}
