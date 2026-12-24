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

/// What the system offers right now (Core Audio, the audio session, or a
/// stand-in for tests).
@MainActor
public protocol AudioHardware: AnyObject {
    func devices(_ direction: AudioDirection) -> [AudioDevice]
    /// What "Automatic" uses now.
    func current(_ direction: AudioDirection) -> AudioDevice?
    /// Called after a device came or went.
    var onChange: (() -> Void)? { get set }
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
    public struct Resolution: Equatable, Sendable {
        /// The device to use (nil: let the system choose).
        public var device: AudioDevice?
        /// The chosen device is not there.
        public var isMissing: Bool
    }

    public nonisolated static func resolve(choice: AudioDevice?, available: [AudioDevice]) -> Resolution {
        guard let choice else { return Resolution(device: nil, isMissing: false) }
        if let same = available.first(where: { $0.id == choice.id }) { return Resolution(device: same, isMissing: false) }
        // Some USB devices get a new id in another port. The name decides
        // then, but only when it is the only one of that name.
        let named = available.filter { $0.name == choice.name }
        if named.count == 1 { return Resolution(device: named[0], isMissing: false) }
        return Resolution(device: nil, isMissing: true)
    }

    public private(set) var inputs: [AudioDevice] = []
    public private(set) var outputs: [AudioDevice] = []
    /// What "Automatic" is right now.
    public private(set) var systemInput: AudioDevice?
    public private(set) var systemOutput: AudioDevice?
    public private(set) var inputChoice: AudioDevice?
    public private(set) var outputChoice: AudioDevice?
    /// A device that is in use went away or came back; for a few seconds.
    public private(set) var notice: String?

    @ObservationIgnored private let hardware: any AudioHardware
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var listeners: [UUID: @MainActor () -> Void] = [:]
    @ObservationIgnored private var noticeTask: Task<Void, Never>?

    public init(hardware: (any AudioHardware)? = nil, defaults: UserDefaults = .standard) {
        self.hardware = hardware ?? SpeechStandIn.current?.hardware ?? SystemAudioHardware()
        self.defaults = defaults
        inputChoice = Self.load(.input, defaults)
        outputChoice = Self.load(.output, defaults)
        read()
        self.hardware.onChange = { [weak self] in self?.changed() }
    }

    public func devices(_ direction: AudioDirection) -> [AudioDevice] { direction == .input ? inputs : outputs }
    public func choice(_ direction: AudioDirection) -> AudioDevice? { direction == .input ? inputChoice : outputChoice }
    public func system(_ direction: AudioDirection) -> AudioDevice? { direction == .input ? systemInput : systemOutput }
    public func resolution(_ direction: AudioDirection) -> Resolution {
        Self.resolve(choice: choice(direction), available: devices(direction))
    }

    /// The name of what is in use now.
    public func usedName(_ direction: AudioDirection) -> String {
        (resolution(direction).device ?? system(direction))?.name ?? (direction == .input ? "No microphone" : "No speaker")
    }

    /// Chooses a device; nil is "Automatic".
    public func choose(_ device: AudioDevice?, _ direction: AudioDirection) {
        guard device != choice(direction) else { return }
        if direction == .input { inputChoice = device } else { outputChoice = device }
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
        let before = AudioDirection.allCases.map { (resolution($0), system($0)) }
        read()
        var words: [String] = []
        var different = false
        for (i, direction) in AudioDirection.allCases.enumerated() {
            let (old, now) = (before[i].0, resolution(direction))
            different = different || old != now || before[i].1 != system(direction)
            guard let choice = choice(direction), old.isMissing != now.isMissing else { continue }
            words.append(now.isMissing ? "\(choice.name) is gone. " + ((system(direction) ?? devices(direction).first) == nil ? (direction == .input ? "There is no other microphone." : "There is no other speaker.") : "Using \(usedName(direction)).") : "\(choice.name) is back.")
        }
        // A headset is a microphone and a speaker: one line says it.
        if let first = words.first { show(Set(words).count == 1 ? first : words.joined(separator: " ")) }
        if different { tell() }
    }

    private func read() {
        inputs = hardware.devices(.input)
        outputs = hardware.devices(.output)
        systemInput = hardware.current(.input)
        systemOutput = hardware.current(.output)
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
