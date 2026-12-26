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
    /// Passes the lines of the transcript on; ends with its last one.
    @ObservationIgnored private var showing: Task<Void, Never>?
    @ObservationIgnored private var listeners: [UUID: AsyncStream<RecorderEvent>.Continuation] = [:]
    @ObservationIgnored private var judge = SilenceJudge()
    @ObservationIgnored private var soundPermission = RecorderPermission.unknown
    @ObservationIgnored private var tried: [SoundOrigin: (at: Double, wait: Double)] = [:]
    @ObservationIgnored private var resumedAt = 0.0
    @ObservationIgnored private var tokens: [any NSObjectProtocol] = []
    /// The last of the changes (start, pause, resume, stop) that were asked for.
    @ObservationIgnored private var lastChange: Task<Void, Never>?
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
        store.all().filter { $0.id != request?.id }
    }

    /// Makes the files of a recording that was cut off (also: gives them again).
    public func finish(_ id: String) async throws -> FinishedRecording {
        if request?.id == id { throw RecorderProblem.busy }
        return try await store.finish(id)
    }

    /// Deletes a recording from this device: the server has it, or nobody wants it.
    public func remove(_ id: String) {
        if request?.id == id { return }
        store.remove(id)
    }

    /// Runs a change after those that were asked for before it.
    private func inTurn<T: Sendable>(_ change: @escaping @MainActor () async throws -> T) -> Task<T, any Error> {
        let task = Task { [lastChange] in
            await lastChange?.value
            return try await change()
        }
        lastChange = Task { _ = await task.result }
        return task
    }

    // MARK: Start

    /// Starts. Asks for permissions that nobody was asked for yet. Throws a
    /// `RecorderProblem`, and then `state` is `failed` with the same.
    public func start(_ request: RecordingRequest) async throws {
        guard self.request == nil else { throw RecorderProblem.busy }
        self.request = request
        notices = []
        segments = []
        levels = RecorderLevels()
        judge = SilenceJudge()
        tried = [:]
        try await inTurn { [self] in
            do { try await open(request) } catch {
                letGo()
                preparing?.cancel()
                if let session { await session.drop(); store.remove(request.id) }
                clear()
                let p = error as? RecorderProblem ?? .microphoneFailed(error.localizedDescription)
                become(.failed(p))
                throw p
            }
        }.value
    }

    private func open(_ request: RecordingRequest) async throws {
        become(.askingPermission)
        var sound: CallSound?
        if case .call(let s) = request.kind { sound = s }
        #if os(iOS)
        if sound != nil, hardware is SystemHardware { throw RecorderProblem.onlyOnMac }
        #endif
        let mic = await hardware.microphonePermission(ask: true)
        if mic != .denied { microphone = hardware.microphone(for: sound) }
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
        let session = try RecordingSession(id: request.id, startedAt: started, room: request.kind == .room, store: store, transcript: transcript) { [weak self] l in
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
                tell(.soundLost, .sound(error))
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
            let t = LiveTranscript(locale: locale, room: request.kind == .room) { [weak self] detail in
                Task { @MainActor in self?.noTranscript(String(localized: "The live transcript stopped. (\(detail))")) }
            }
            transcript = t
            showing = Task { [weak self, lines = t.lines] in for await l in lines { self?.show(l) } }
            preparing = Task { [weak self] in
                do { try await t.start() } catch { self?.noTranscript(String(localized: "The live transcript could not start. (\(error.localizedDescription))")) }
            }
        case .needsDownload(let l):
            noTranscript(String(localized: "There is no live transcript: \(Self.name(l)) is not downloaded on this device."))
        case .unsupported:
            noTranscript(String(localized: "There is no live transcript: this device can't write down \(Self.name(request.language ?? Locale.current))."))
        }
    }

    private static func name(_ l: Locale) -> String { Locale(identifier: Bundle.main.preferredLocalizations.first ?? "en").localizedString(forIdentifier: l.identifier) ?? l.identifier }

    private func noTranscript(_ text: String) {
        tell(RecorderNotice(kind: .noTranscript, text: text, hint: String(localized: "The recording goes on. The full transcript is made afterwards.")))
    }

    // MARK: Pause and go on

    public func pause() async { await pause(.user) }

    // Pausing cannot fail: only the queue of changes knows errors.
    private func pause(_ reason: PauseReason) async { _ = await pausing(reason).result }

    @discardableResult
    private func pausing(_ reason: PauseReason) -> Task<Void, any Error> {
        inTurn { [self] in
            guard state == .recording, let session else { return }
            let now = hardware.clock.now()
            become(.paused(reason))
            await session.pause(at: now, clock: hardware.clock)
            // After an interruption the microphone is closed already, and it still
            // has to tell when the phone call is over.
            if reason != .interrupted { microphone?.stop() }
            callSound?.stop()
            levels = RecorderLevels()
        }
    }

    /// Goes on after a pause of any kind. When the microphone does not start,
    /// the pause goes on and a notice says why.
    public func resume() async throws {
        do { try await resuming { if case .paused = $0 { true } else { false } }.value } catch {
            tell(.microphoneLost, error as? RecorderProblem ?? .microphoneFailed(error.localizedDescription))
            throw error
        }
    }

    /// Goes on when the pause, once its turn has come, is one of these.
    @discardableResult
    private func resuming(_ from: @escaping @MainActor (RecorderState) -> Bool) -> Task<Void, any Error> {
        inTurn { [self] in
            guard from(state), let session else { return }
            let now = hardware.clock.now()
            session.begin(at: now)
            resumedAt = now
            tried = [:]
            do {
                if let microphone { try listen(microphone, .me) }
            } catch {
                // Still a pause; the user or the end of the phone call tries again.
                await session.pause(at: now, clock: hardware.clock)
                throw error
            }
            if let callSound { do { try listen(callSound, .others) } catch { tell(.soundLost, .sound(error)) } }
            end(.interrupted)
            become(.recording)
        }
    }

    // MARK: Stop

    /// Stops and makes the files. When that fails (a full disk) the sound is
    /// still there: `finish(id)` tries again.
    @discardableResult
    public func stop() async throws -> FinishedRecording {
        if let ending { return try await ending.value }
        guard state.isActive, session != nil, let id = request?.id else { throw RecorderProblem.notRecording }
        let task = inTurn { [self] in try await close(id) }
        ending = task
        defer { ending = nil }
        return try await task.value
    }

    private func close(_ id: String) async throws -> FinishedRecording {
        // It was discarded while this waited.
        guard state.isActive else { throw RecorderProblem.notRecording }
        let now = hardware.clock.now()
        become(.finishing)
        beat?.cancel()
        preparing?.cancel()
        var problem: RecorderProblem?
        do { try await session?.end(at: now, clock: hardware.clock) } catch { problem = .disk(error) }
        letGo()
        // The last lines reach the app before it hears that this is over.
        await showing?.value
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
        _ = await inTurn { [self] in
            guard state.isActive else { return }
            beat?.cancel()
            preparing?.cancel()
            letGo()
            // First, so that a look at the devices that is on its way opens none again.
            let session = session
            self.session = nil
            await session?.drop()
            clear()
            store.remove(id)
            become(.idle)
        }.result
    }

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
        showing?.cancel()
        showing = nil
        request = nil
        startedAt = nil
    }

    // MARK: What the devices say

    private func hear(_ news: SourceNews, _ origin: SoundOrigin) {
        guard state.isActive else { return }
        switch news {
        case .device(let name):
            end(.microphoneLost)
            tell(RecorderNotice(kind: .microphoneChanged, text: name.isEmpty ? String(localized: "Acorn records with another microphone now.") : String(localized: "Acorn records with \(name) now.")))
        case .interrupted:
            guard state == .recording else { return }
            tell(RecorderNotice(kind: .interrupted, text: String(localized: "The recording is paused: something else uses the microphone."), hint: String(localized: "It goes on by itself afterwards. If not, tap Resume.")))
            pausing(.interrupted)
        case .interruptionOver:
            // When it fails the pause goes on, and the notice says what to do.
            resuming { $0 == .paused(.interrupted) }
        case .lost:
            if origin == .me {
                tell(RecorderNotice(kind: .microphoneLost, text: String(localized: "The microphone is gone."), hint: callSound == nil ? String(localized: "Connect one, and the recording goes on.") : String(localized: "The call is still recorded. Connect one, and you are heard again.")))
            } else { tell(.soundLost, .soundFailed(String(localized: "Acorn tries again."))) }
        case .appQuit: tell(RecorderNotice(kind: .callAppQuit, text: String(localized: "The app of the call was closed."), hint: String(localized: "Stop the recording if the call is over.")))
        case .appBack: end(.callAppQuit)
        }
    }

    /// Twice a second.
    private func tick() async {
        guard state == .recording, let session else { return }
        let now = hardware.clock.now()
        session.tick(now: now)

        let free = freeBytes(store.directory)
        if free < Self.stopBelow { return diskFailed(.diskFull) }
        if free < Self.warnBelow {
            if !notices.contains(where: { $0.kind == .diskLow }) {
                tell(RecorderNotice(kind: .diskLow, text: String(localized: "The disk is almost full."), hint: String(localized: "The recording stops soon. Delete some files to go on.")))
            }
        } else { end(.diskLow) }

        // A device that says nothing for three seconds is opened again, with
        // more patience each time: up to half a minute.
        for (source, origin) in [(microphone, SoundOrigin.me), (callSound, .others)] {
            guard let source else { continue }
            if source.health.waiting { continue }
            if let last = session.lastSound(from: origin), now - last < 3 {
                tried[origin] = nil
                if origin == .me { end(.microphoneLost) } else { end(.soundLost) }
                continue
            }
            let (at, wait) = tried[origin] ?? (0, 3)
            guard now - max(session.lastSound(from: origin) ?? 0, resumedAt, at) >= wait else { continue }
            tried[origin] = (now, min(wait * 2, 30))
            do { try source.restart() } catch {
                if origin == .me { hear(.lost, .me) } else { tell(.soundLost, .sound(error)) }
            }
        }

        // The user allowed it in the meantime.
        beats += 1
        if callSound == nil, case .call(let sound) = request?.kind, beats % 6 == 0, await hardware.soundPermission(ask: false) == .granted, state == .recording, self.session === session {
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
                tell(RecorderNotice(kind: .soundSilent, text: String(localized: "Acorn hears only silence from the call."), hint: String(localized: "If people are talking, allow Acorn in System Settings › Privacy & Security › Screen & System Audio Recording, then stop and start the recording."), settingsURL: RecorderProblem.soundDenied.settingsURL))
            }
        }
    }

    private func diskFailed(_ p: RecorderProblem) {
        guard state.isActive, ending == nil else { return }
        tell(RecorderNotice(kind: .stoppedDiskFull, text: p == .diskFull ? String(localized: "The recording stopped: the disk is full.") : String(localized: "The recording stopped: it could not be saved."), hint: String(localized: "What was recorded until now is kept.")))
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
                do { return try await resuming { $0 == .paused(.sleep) || $0 == .paused(.interrupted) }.value } catch { continue }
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

    private func send(_ e: RecorderEvent) { for l in listeners.values { l.yield(e) } }
}
