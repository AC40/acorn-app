@preconcurrency import AVFoundation
import Foundation
import Observation
#if os(iOS)
import MediaPlayer
#endif

/// Where the voice for a text comes from.
public struct SpeechVoice: Sendable {
    /// Sound (mp3 or wav) that the server made.
    public struct Sound: Sendable {
        public var data: Data
        /// The name of the voice, for the user.
        public var name: String?
        /// Whose voice it is, for example "ElevenLabs".
        public var maker: String
        public init(data: Data, name: String?, maker: String) {
            self.data = data
            self.name = name
            self.maker = maker
        }
        /// What a file of it is called: the player goes by it.
        var fileExtension: String { data.starts(with: Data("RIFF".utf8)) ? "wav" : "mp3" }
    }

    /// The server has no voice (no key). The device reads, without a note.
    public struct NoServerVoice: Error { public init() {} }

    /// Makes sound of a piece of text on the server; nil: use the device's
    /// own voice.
    public var server: (@Sendable (String) async throws -> Sound)?
    /// The wanted voice of this device.
    public var system: String?
    public var terms: [SpokenTerm]
    /// For a sample: this voice or none.
    public var isExact: Bool

    public init(server: (@Sendable (String) async throws -> Sound)? = nil, system: String? = nil, terms: [SpokenTerm] = [], isExact: Bool = false) {
        self.server = server
        self.system = system
        self.terms = terms
        self.isExact = isExact
    }
}

/// Reads one text aloud: play, pause, speed. Every piece becomes a sound
/// first, from the server or from the device, and one player plays them all.
@MainActor
@Observable
public final class SpeechReader {
    public enum Phase: Equatable, Sendable { case idle, loading, playing, paused }

    public private(set) var phase: Phase = .idle
    /// The id of the message that is read.
    public private(set) var item: String?
    /// Whose words they are.
    public private(set) var title = ""
    /// Which voice reads, for example "Lily · ElevenLabs".
    public private(set) var voiceName = ""
    /// Why it is another voice than wanted.
    public private(set) var note: String?
    public private(set) var problem: SpeechProblem?
    /// 0 to 1, by the length of the text.
    public private(set) var progress: Double = 0
    public var speed: Double {
        didSet {
            player?.rate = Float(speed)
            defaults.set(speed, forKey: Self.speedKey)
            tellSystem()
        }
    }

    public static let speeds: [Double] = [0.75, 1, 1.25, 1.5, 1.75, 2]
    private static let speedKey = "acorn.read.speed"

    public var isActive: Bool { phase != .idle }

    @ObservationIgnored private let devices: AudioDevices
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let makePlayer: @MainActor (URL) throws -> any SoundPlayer
    @ObservationIgnored private var pieces: [String] = []
    @ObservationIgnored private var index = 0
    @ObservationIgnored private var voice = SpeechVoice()
    @ObservationIgnored private var player: (any SoundPlayer)?
    @ObservationIgnored private var sounds: [Int: Task<Sound, any Error>] = [:]
    @ObservationIgnored private var run = 0
    @ObservationIgnored private var ticker: Task<Void, Never>?
    @ObservationIgnored private var listener: UUID?
    /// While it still loads: be ready, and wait for the user. Nothing sounds yet
    /// that could be paused, but the wish must not be lost.
    @ObservationIgnored private var pausesWhenReady = false
    @ObservationIgnored private var wasMissing = false
    /// The speaker that "Automatic" uses, when the system lists it. The iPhone
    /// lists only its own and tells itself when a headset goes.
    @ObservationIgnored private var route: AudioDevice?
    @ObservationIgnored private var tokens: [any NSObjectProtocol] = []

    struct Sound: Sendable {
        var url: URL
        var voiceName: String
        var note: String?
        var isDevice = false
    }

    public convenience init(devices: AudioDevices = .shared, defaults: UserDefaults = .standard) {
        self.init(devices: devices, defaults: defaults) { try devices.hardware.makePlayer(for: $0) }
    }

    init(devices: AudioDevices, defaults: UserDefaults, makePlayer: @escaping @MainActor (URL) throws -> any SoundPlayer) {
        self.devices = devices
        self.defaults = defaults
        self.makePlayer = makePlayer
        let saved = defaults.double(forKey: Self.speedKey)
        speed = Self.speeds.contains(saved) ? saved : 1
    }

    /// Reads a Markdown text aloud from its start. What was read before stops.
    public func read(_ markdown: String, item: String, title: String, voice: SpeechVoice) {
        stop()
        self.item = item
        self.title = title
        self.voice = voice
        pieces = SpeechText.pieces(SpeechText.plain(markdown))
        guard !pieces.isEmpty else {
            self.item = nil
            problem = .nothingToRead
            return
        }
        voiceName = ""
        phase = .loading
        route = listedRoute
        wasMissing = devices.resolution(.output) == .missing
        listener = devices.listen { [weak self] in self?.deviceChanged() }
        openSession()
        play(0)
    }

    public func toggle() {
        switch phase {
        case .playing: pause()
        case .paused, .loading: resume()
        case .idle: break
        }
    }

    public func pause() {
        if phase == .loading { pausesWhenReady = true }
        guard phase == .playing else { return }
        player?.pause()
        phase = .paused
        tellSystem()
    }

    public func resume() {
        pausesWhenReady = false
        guard phase == .paused, let player else { return }
        activate()
        if player.play() { phase = .playing } else { fail(SpeechProblem.voiceFailed(String(localized: "The sound did not start."))) }
        tellSystem()
    }

    /// Goes back or forward; over the end of a piece into the next one.
    public func jump(_ seconds: Double) {
        guard let player, phase == .playing || phase == .paused else { return }
        let to = player.time + seconds
        if to < 0, index > 0, player.time < 2 { play(index - 1) } else if to >= player.duration { index + 1 < pieces.count ? play(index + 1) : stop() } else { player.time = max(0, to) }
    }

    /// The next speed of the list, from the fastest to the slowest again.
    public func nextSpeed() {
        speed = Self.speeds.first { $0 > speed + 0.01 } ?? Self.speeds[0]
    }

    public func stop() {
        run += 1
        ticker?.cancel()
        player?.stop()
        player = nil
        pausesWhenReady = false
        for (_, t) in sounds {
            t.cancel()
            Task { if let s = try? await t.value { try? FileManager.default.removeItem(at: s.url) } }
        }
        sounds = [:]
        devices.stopListening(listener)
        listener = nil
        let was = phase
        phase = .idle
        item = nil
        note = nil
        problem = nil
        progress = 0
        if was != .idle { closeSession() }
    }

    public func dismissProblem() { problem = nil }

    // MARK: Pieces

    private func play(_ i: Int) {
        let mine = run
        index = i
        player?.stop()
        player = nil
        ticker?.cancel()
        if phase != .loading { phase = .loading }
        let sound = make(i)
        Task {
            do {
                let s = try await sound.value
                guard mine == run, index == i else { return }
                voiceName = s.voiceName
                note = s.note
                let p = try makePlayer(s.url)
                p.rate = Float(speed)
                p.device = devices.resolution(.output).device?.id
                p.onEnd = { [weak self] in
                    guard let self, mine == self.run, self.index == i else { return }
                    if i + 1 < self.pieces.count { self.play(i + 1) } else { self.stop() }
                }
                player = p
                if pausesWhenReady {
                    pausesWhenReady = false
                    phase = .paused
                } else {
                    guard p.play() else { throw SpeechProblem.voiceFailed(String(localized: "The sound did not start.")) }
                    phase = .playing
                }
                tellSystem()
                tick(mine)
                if i + 1 < pieces.count { _ = make(i + 1) } // no gap
            } catch is CancellationError {
            } catch {
                if mine == run { fail(error) }
            }
        }
    }

    private func make(_ i: Int) -> Task<Sound, any Error> {
        if let t = sounds[i] { return t }
        let text = pieces[i], voice = voice, all = pieces.joined(separator: " ")
        // Once the server failed, the rest stays with the device's voice: no
        // change of voice in every sentence.
        let before = i > 0 ? sounds[i - 1] : nil
        let t = Task { () throws -> Sound in
            let last = try? await before?.value
            var note = last?.note
            if let server = voice.server, last?.isDevice != true {
                do {
                    let sound = try await server(text) // the server knows the terms
                    let url = FileManager.default.temporaryDirectory.appending(path: "acorn-speech-\(UUID().uuidString).\(sound.fileExtension)")
                    try sound.data.write(to: url)
                    return Sound(url: url, voiceName: Self.name(server: sound.name, maker: sound.maker))
                } catch is CancellationError {
                    throw CancellationError()
                } catch is SpeechVoice.NoServerVoice where !voice.isExact {
                } catch where voice.isExact {
                    throw SpeechProblem.voiceFailed(Self.words(error))
                } catch {
                    try Task.checkCancellation()
                    note = String(localized: "\(Self.words(error)) This is the voice of your device.")
                }
            }
            let v = voice.isExact ? SystemVoice.find(voice.system) : SystemVoice.best(for: all, wanted: voice.system)
            let url = try await VoiceFile.make(SpeechText.pronounce(text, voice.terms), voice: v)
            return Sound(url: url, voiceName: Self.name(system: v), note: note, isDevice: true)
        }
        sounds[i] = t
        return t
    }

    nonisolated static func name(server: String?, maker: String) -> String { [server, maker].compactMap { $0?.isEmpty == false ? $0 : nil }.joined(separator: " · ") }

    nonisolated static func name(system v: SystemVoice?) -> String {
        #if os(macOS)
        let here = String(localized: "this Mac (voice)", defaultValue: "this Mac")
        #else
        let here = String(localized: "this iPhone")
        #endif
        return [v?.name, here].compactMap { $0 }.joined(separator: " · ")
    }

    private nonisolated static func words(_ error: any Error) -> String {
        let s = error.localizedDescription.trimmingCharacters(in: .whitespacesAndNewlines)
        return s.isEmpty ? String(localized: "The voice service did not answer.") : s.hasSuffix(".") ? s : s + "."
    }

    private func fail(_ error: any Error) {
        stop()
        problem = error as? SpeechProblem ?? .voiceFailed(error.localizedDescription)
    }

    private func tick(_ mine: Int) {
        let total = Double(max(1, pieces.reduce(0) { $0 + $1.count }))
        let before = Double(pieces[..<index].reduce(0) { $0 + $1.count })
        let long = Double(pieces[index].count)
        ticker = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, mine == self.run, let p = self.player else { return }
                let part = p.duration > 0 ? min(1, p.time / p.duration) : 0
                let now = (before + long * part) / total
                if abs(now - self.progress) > 0.002 { self.progress = now }
                try? await Task.sleep(for: .milliseconds(200))
            }
        }
    }

    // MARK: Devices

    private func deviceChanged() {
        let now = devices.resolution(.output)
        // The headphones are gone: what was private must not come out of the
        // loudspeaker. The user presses play when that is fine.
        let routeIsGone = now == .automatic && route.map { old in !devices.devices(.output).contains { $0.id == old.id } } == true
        let lost = (now == .missing && !wasMissing) || routeIsGone
        wasMissing = now == .missing
        route = listedRoute
        if lost { pause() }
        player?.device = now.device?.id
    }

    private var listedRoute: AudioDevice? {
        devices.system(.output).flatMap { now in devices.devices(.output).first { $0.id == now.id } }
    }

    private func openSession() {
        #if os(iOS)
        let session = AVAudioSession.sharedInstance()
        if devices.choice(.output)?.id == SystemAudioHardware.receiver.id {
            // Only this category can use the speaker at the ear.
            try? session.setCategory(.playAndRecord, mode: .default, options: [.allowBluetoothA2DP])
        } else {
            try? session.setCategory(.playback, mode: .spokenAudio)
        }
        let center = NotificationCenter.default
        tokens.append(center.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: .main) { [weak self] n in
            let began = (n.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt) == AVAudioSession.InterruptionType.began.rawValue
            MainActor.assumeIsolated { if began { self?.pause() } }
        })
        tokens.append(center.addObserver(forName: AVAudioSession.routeChangeNotification, object: nil, queue: .main) { [weak self] n in
            let gone = (n.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt) == AVAudioSession.RouteChangeReason.oldDeviceUnavailable.rawValue
            MainActor.assumeIsolated { if gone { self?.pause() } }
        })
        let remote = MPRemoteCommandCenter.shared()
        remote.playCommand.addTarget { [weak self] _ in MainActor.assumeIsolated { self?.resume() }; return .success }
        remote.pauseCommand.addTarget { [weak self] _ in MainActor.assumeIsolated { self?.pause() }; return .success }
        remote.togglePlayPauseCommand.addTarget { [weak self] _ in MainActor.assumeIsolated { self?.toggle() }; return .success }
        remote.stopCommand.addTarget { [weak self] _ in MainActor.assumeIsolated { self?.stop() }; return .success }
        #endif
        activate()
    }

    private func activate() {
        #if os(iOS)
        try? AVAudioSession.sharedInstance().setActive(true)
        #endif
    }

    private func closeSession() {
        #if os(iOS)
        tokens.forEach(NotificationCenter.default.removeObserver)
        tokens = []
        let remote = MPRemoteCommandCenter.shared()
        for c in [remote.playCommand, remote.pauseCommand, remote.togglePlayPauseCommand, remote.stopCommand] { c.removeTarget(nil) }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        #endif
    }

    /// The lock screen of the iPhone.
    private func tellSystem() {
        #if os(iOS)
        guard isActive, let player else { return }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = [
            MPMediaItemPropertyTitle: title, MPMediaItemPropertyArtist: voiceName,
            MPNowPlayingInfoPropertyPlaybackRate: phase == .playing ? speed : 0,
            MPNowPlayingInfoPropertyElapsedPlaybackTime: player.time, MPMediaItemPropertyPlaybackDuration: player.duration,
        ]
        #endif
    }
}

/// Plays one sound.
@MainActor
protocol SoundPlayer: AnyObject {
    var rate: Float { get set }
    var time: TimeInterval { get set }
    var duration: TimeInterval { get }
    /// The id of the speaker; nil is the system's. Only the Mac can choose.
    var device: String? { get set }
    var onEnd: (@MainActor () -> Void)? { get set }
    func play() -> Bool
    func pause()
    func stop()
}

@MainActor
final class FilePlayer: NSObject, SoundPlayer, AVAudioPlayerDelegate {
    private let player: AVAudioPlayer
    var onEnd: (@MainActor () -> Void)?

    init(_ url: URL) throws {
        player = try AVAudioPlayer(contentsOf: url)
        super.init()
        player.enableRate = true
        player.delegate = self
        player.prepareToPlay()
    }

    var rate: Float {
        get { player.rate }
        set { player.rate = newValue }
    }
    var time: TimeInterval {
        get { player.currentTime }
        set { player.currentTime = newValue }
    }
    var duration: TimeInterval { player.duration }
    var device: String? {
        didSet {
            #if os(macOS)
            guard device != oldValue else { return }
            let was = player.isPlaying
            player.currentDevice = device
            if was, !player.isPlaying { player.play() }
            #endif
        }
    }

    func play() -> Bool { player.play() }
    func pause() { player.pause() }
    func stop() { player.stop() }

    nonisolated func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        Task { @MainActor in onEnd?() }
    }
}

/// Runs like a player and makes no sound (test runs).
@MainActor
final class SilentPlayer: SoundPlayer {
    let duration: TimeInterval
    var device: String?
    var onEnd: (@MainActor () -> Void)?
    var rate: Float = 1 { didSet { mark(oldValue) } }
    private var at: TimeInterval = 0
    private var since: ContinuousClock.Instant?
    private var task: Task<Void, Never>?

    init(_ url: URL) throws { duration = try AVAudioPlayer(contentsOf: url).duration }
    init(duration: TimeInterval) { self.duration = duration }

    var time: TimeInterval {
        get { min(duration, at + (since.map { ($0.duration(to: .now) / .seconds(1)) * Double(rate) } ?? 0)) }
        set { at = newValue; if since != nil { since = .now; wait() } }
    }

    private func mark(_ old: Float) {
        guard let s = since else { return }
        at += (s.duration(to: .now) / .seconds(1)) * Double(old)
        since = .now
        wait()
    }

    func play() -> Bool { since = .now; wait(); return true }
    func pause() { at = time; since = nil; task?.cancel() }
    func stop() { pause() }

    private func wait() {
        task?.cancel()
        let left = max(0, duration - time) / Double(rate)
        task = Task { [weak self] in
            try? await Task.sleep(for: .seconds(left))
            if !Task.isCancelled { self?.pause(); self?.onEnd?() }
        }
    }
}
