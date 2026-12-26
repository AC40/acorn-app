import Foundation
import Observation

/// A microphone or a speaker.
public struct AudioDevice: Identifiable, Hashable, Codable, Sendable {
    /// The system's id for it. It stays the same when it is plugged in again.
    public var id: String
    public var name: String

    public init(id: String, name: String) {
        self.id = id
        self.name = name
    }
}

public enum AudioDirection: String, Sendable, CaseIterable {
    case input, output
}

/// The sound of this device, or a stand-in for tests. Everything that differs
/// between the two is here, so nothing else has to ask which one it is.
@MainActor
protocol AudioHardware: AnyObject {
    func devices(_ direction: AudioDirection) -> [AudioDevice]
    /// What "Automatic" uses now.
    func current(_ direction: AudioDirection) -> AudioDevice?
    /// Called after a device came or went.
    var onChange: (() -> Void)? { get set }
    /// Asks for the microphone when nobody has asked before. Throws a `SpeechProblem`.
    func askForMicrophone() async throws
    func makeInput(for devices: AudioDevices) -> any DictationInput
    func makeRecognizer(for locale: Locale, terms: [String]) -> any Recognizer
    func makePlayer(for url: URL) throws -> any SoundPlayer
}

/// The microphone and the speaker Acorn uses on this device, for calls,
/// dictation and reading aloud.
///
/// The choice stays saved when its device goes away: Acorn uses the system's
/// device meanwhile, says so, and goes back as soon as it is there again.
@MainActor
@Observable
public final class AudioDevices {
    public static let shared = AudioDevices()

    /// What a choice means with the devices that are there.
    public enum Resolution: Equatable, Sendable {
        /// Nothing was chosen: the system decides.
        case automatic
        case device(AudioDevice)
        /// The chosen device is not there; the system decides meanwhile.
        case missing

        /// The device to use (nil: let the system choose).
        public var device: AudioDevice? { if case .device(let d) = self { d } else { nil } }
    }

    public nonisolated static func resolve(choice: AudioDevice?, available: [AudioDevice]) -> Resolution {
        guard let choice else { return .automatic }
        if let same = available.first(where: { $0.id == choice.id }) { return .device(same) }
        // Some USB devices get a new id in another port. The name decides
        // then, but only when it is the only one of that name.
        let named = available.filter { $0.name == choice.name }
        return named.count == 1 ? .device(named[0]) : .missing
    }

    /// All there is to know about one direction.
    private struct Side {
        var available: [AudioDevice] = []
        /// What "Automatic" is right now.
        var system: AudioDevice?
        var choice: AudioDevice?
        var resolution: Resolution { AudioDevices.resolve(choice: choice, available: available) }
    }

    private var input = Side()
    private var output = Side()
    /// A device that is in use went away or came back; for a few seconds.
    public private(set) var notice: String?

    @ObservationIgnored let hardware: any AudioHardware
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var listeners: [UUID: @MainActor () -> Void] = [:]
    @ObservationIgnored private var noticeTask: Task<Void, Never>?

    /// Without `hardware`: the real devices, or the stand-in of this run.
    public convenience init(hardware: StandInHardware? = nil, defaults: UserDefaults = .standard) {
        let standIn = hardware ?? (SpeechStandIn.path == nil ? nil : StandInHardware())
        self.init(on: standIn ?? SystemAudioHardware(), defaults: defaults)
    }

    private init(on hardware: any AudioHardware, defaults: UserDefaults) {
        self.hardware = hardware
        self.defaults = defaults
        input.choice = Self.load(.input, defaults)
        output.choice = Self.load(.output, defaults)
        read()
        hardware.onChange = { [weak self] in self?.changed() }
    }

    private subscript(direction: AudioDirection) -> Side {
        get { direction == .input ? input : output }
        set { if direction == .input { input = newValue } else { output = newValue } }
    }

    /// Made-up devices of a check: whoever has devices of its own must leave
    /// the real ones alone.
    public var areMadeUp: Bool { hardware is StandInHardware }

    /// Asks for the microphone when nobody has asked before. Throws a `SpeechProblem`.
    public func askForMicrophone() async throws { try await hardware.askForMicrophone() }

    public func devices(_ direction: AudioDirection) -> [AudioDevice] { self[direction].available }
    public func choice(_ direction: AudioDirection) -> AudioDevice? { self[direction].choice }
    /// What "Automatic" is right now.
    public func system(_ direction: AudioDirection) -> AudioDevice? { self[direction].system }
    public func resolution(_ direction: AudioDirection) -> Resolution { self[direction].resolution }

    /// The name of what is in use now.
    public func usedName(_ direction: AudioDirection) -> String {
        (resolution(direction).device ?? system(direction))?.name ?? (direction == .input ? String(localized: "No microphone") : String(localized: "No speaker"))
    }

    /// Chooses a device; nil is "Automatic".
    public func choose(_ device: AudioDevice?, _ direction: AudioDirection) {
        guard device != choice(direction) else { return }
        self[direction].choice = device
        let key = Self.key(direction)
        if let device, let raw = try? JSONEncoder().encode(device) { defaults.set(raw, forKey: key) } else { defaults.removeObject(forKey: key) }
        show(nil)
        tell()
    }

    /// Calls `action` after each change of a choice or a device. Keep the
    /// token and give it to `stopListening`.
    public func listen(_ action: @escaping @MainActor () -> Void) -> UUID {
        let id = UUID()
        listeners[id] = action
        return id
    }

    public func stopListening(_ id: UUID?) {
        if let id { listeners[id] = nil }
    }

    public func refresh() { changed() }

    private func changed() {
        let before = (input, output)
        read()
        var words: [String] = []
        var different = false
        for (old, direction) in [(before.0, AudioDirection.input), (before.1, .output)] {
            let now = self[direction]
            different = different || old.resolution != now.resolution || old.system != now.system
            if let choice = now.choice, (old.resolution == .missing) != (now.resolution == .missing) { words.append(news(of: choice, direction)) }
        }
        // A headset is a microphone and a speaker: one line says it.
        if let first = words.first { show(Set(words).count == 1 ? first : words.joined(separator: " ")) }
        if different { tell() }
    }

    /// The chosen device went away or came back.
    private func news(of choice: AudioDevice, _ direction: AudioDirection) -> String {
        guard resolution(direction) == .missing else { return String(localized: "\(choice.name) is back.") }
        let gone = String(localized: "\(choice.name) is gone.") + " "
        if let other = system(direction) ?? devices(direction).first { return gone + String(localized: "Using \(other.name).") }
        return gone + (direction == .input ? String(localized: "There is no other microphone.") : String(localized: "There is no other speaker."))
    }

    private func read() {
        for direction in AudioDirection.allCases {
            self[direction].available = hardware.devices(direction)
            self[direction].system = hardware.current(direction)
        }
    }

    private func tell() {
        for l in listeners.values { l() }
    }

    /// Tells the user something about the devices in use, for some seconds.
    public func say(_ text: String) { show(text) }

    private func show(_ text: String?) {
        noticeTask?.cancel()
        notice = text
        guard text != nil else { return }
        noticeTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(6))
            if !Task.isCancelled { self?.notice = nil }
        }
    }

    private static func key(_ d: AudioDirection) -> String { "acorn.audio.\(d.rawValue)" }

    private static func load(_ d: AudioDirection, _ defaults: UserDefaults) -> AudioDevice? {
        defaults.data(forKey: key(d)).flatMap { try? JSONDecoder().decode(AudioDevice.self, from: $0) }
    }
}
