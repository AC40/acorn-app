@preconcurrency import AVFoundation
import Foundation

public struct SpeechStandIn: Codable, Sendable, Equatable {
    public enum Permission: String, Codable, Sendable { case granted, denied, undetermined }

    public var inputs: [AudioDevice]?
    public var outputs: [AudioDevice]?
    public var systemInput: String?
    public var systemOutput: String?
    public var permission: Permission?
    public var recording: String?
    public var words: String?
    public var wordsPerSecond: Double?

    public init() {}

    static var path: String? { ProcessInfo.processInfo.environment["ACORN_SPEECH_STANDIN"].flatMap { $0.isEmpty ? nil : $0 } }

    public static var current: SpeechStandIn? {
        guard let path else { return nil }
        guard let raw = FileManager.default.contents(atPath: path), let s = try? JSONDecoder().decode(SpeechStandIn.self, from: raw) else { return SpeechStandIn() }
        return s
    }
}

@MainActor
public class StandInHardware: AudioHardware {
    var onChange: (() -> Void)?
    public var state: SpeechStandIn {
        didSet { if state != oldValue { onChange?() } }
    }
    private var task: Task<Void, Never>?

    public init(_ state: SpeechStandIn? = nil) {
        self.state = state ?? SpeechStandIn.current ?? SpeechStandIn()
        guard state == nil else { return }
        task = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(500))
                self?.readFile()
            }
        }
    }

    isolated deinit { task?.cancel() }

    private func readFile() {
        if task != nil, let now = SpeechStandIn.current { state = now }
    }

    func devices(_ direction: AudioDirection) -> [AudioDevice] { (direction == .input ? state.inputs : state.outputs) ?? [] }

    func current(_ direction: AudioDirection) -> AudioDevice? {
        let id = direction == .input ? state.systemInput : state.systemOutput
        return devices(direction).first { $0.id == id } ?? devices(direction).first
    }

    func askForMicrophone() throws {
        readFile()
        if state.permission == .denied { throw SpeechProblem.microphoneDenied }
    }

    func makeInput(for devices: AudioDevices) -> any DictationInput {
        readFile()
        return state.recording.map { RecordedInput(url: URL(filePath: $0)) } ?? SilentInput()
    }

    func makeRecognizer(for locale: Locale, terms: [String]) -> any Recognizer {
        readFile()
        return state.words.map { ScriptedRecognizer(words: $0, perSecond: state.wordsPerSecond ?? 3) } ?? DeviceRecognizer(locale: locale, terms: terms)
    }

    func makePlayer(for url: URL) throws -> any SoundPlayer { try SilentPlayer(url) }
}

@MainActor
final class SilentInput: DictationInput {
    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void, onFailure: @escaping @MainActor (any Error) -> Void) {}
    func restart() {}
    func stop() {}
}

@MainActor
final class RecordedInput: DictationInput {
    private let url: URL
    private var task: Task<Void, Never>?

    init(url: URL) { self.url = url }

    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void, onFailure: @escaping @MainActor (any Error) -> Void) throws {
        let file: AVAudioFile
        do { file = try AVAudioFile(forReading: url) } catch { throw SpeechProblem.microphoneFailed(error.localizedDescription) }
        let frames = AVAudioFrameCount(file.processingFormat.sampleRate / 10)
        task = Task {
            while !Task.isCancelled, let buffer = AVAudioPCMBuffer(pcmFormat: file.processingFormat, frameCapacity: frames),
                  (try? file.read(into: buffer, frameCount: frames)) != nil, buffer.frameLength > 0 {
                onBuffer(buffer)
                try? await Task.sleep(for: .milliseconds(100))
            }
        }
    }

    func restart() throws {}
    func stop() { task?.cancel() }
}
