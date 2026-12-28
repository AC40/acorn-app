import Foundation
import Observation

public struct AudioDevice: Identifiable, Hashable, Codable, Sendable {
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

@MainActor
protocol AudioHardware: AnyObject {
    func devices(_ direction: AudioDirection) -> [AudioDevice]
    func current(_ direction: AudioDirection) -> AudioDevice?
    var onChange: (() -> Void)? { get set }
    func askForMicrophone() async throws
    func makeInput(for devices: AudioDevices) -> any DictationInput
    func makeRecognizer(for locale: Locale, terms: [String]) -> any Recognizer
    func makePlayer(for url: URL) throws -> any SoundPlayer
}

@MainActor
@Observable
public final class AudioDevices {
    public static let shared = AudioDevices()

    public enum Resolution: Equatable, Sendable {
        case automatic
        case device(AudioDevice)
        case missing

        public var device: AudioDevice? { if case .device(let d) = self { d } else { nil } }
    }

    public nonisolated static func resolve(choice: AudioDevice?, available: [AudioDevice]) -> Resolution {
        guard let choice else { return .automatic }
        if let same = available.first(where: { $0.id == choice.id }) { return .device(same) }
        let named = available.filter { $0.name == choice.name }
        return named.count == 1 ? .device(named[0]) : .missing
    }

    private struct Side {
        var available: [AudioDevice] = []
        var system: AudioDevice?
        var choice: AudioDevice?
        var resolution: Resolution { AudioDevices.resolve(choice: choice, available: available) }
    }

    private var input = Side()
    private var output = Side()
    public private(set) var notice: String?

    @ObservationIgnored let hardware: any AudioHardware
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var listeners: [UUID: @MainActor () -> Void] = [:]
    @ObservationIgnored private var noticeTask: Task<Void, Never>?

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

    public var areMadeUp: Bool { hardware is StandInHardware }

    public func askForMicrophone() async throws { try await hardware.askForMicrophone() }

    public func devices(_ direction: AudioDirection) -> [AudioDevice] { self[direction].available }
    public func choice(_ direction: AudioDirection) -> AudioDevice? { self[direction].choice }
    public func system(_ direction: AudioDirection) -> AudioDevice? { self[direction].system }
    public func resolution(_ direction: AudioDirection) -> Resolution { self[direction].resolution }

    public func usedName(_ direction: AudioDirection) -> String {
        (resolution(direction).device ?? system(direction))?.name ?? (direction == .input ? String(localized: "No microphone") : String(localized: "No speaker"))
    }

    public func choose(_ device: AudioDevice?, _ direction: AudioDirection) {
        guard device != choice(direction) else { return }
        self[direction].choice = device
        let key = Self.key(direction)
        if let device, let raw = try? JSONEncoder().encode(device) { defaults.set(raw, forKey: key) } else { defaults.removeObject(forKey: key) }
        show(nil)
        tell()
    }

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
        if let first = words.first { show(Set(words).count == 1 ? first : words.joined(separator: " ")) }
        if different { tell() }
    }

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
