@preconcurrency import AVFoundation
import Foundation

/// Stands in for microphones, speakers and the microphone permission in test
/// runs: nothing is recorded and nothing makes a sound.
///
/// `ACORN_SPEECH_STANDIN` names a JSON file. Acorn reads it again when it
/// changes, so a test can pull out a headset while the app runs. In a normal
/// start the variable is not there and this does nothing.
public struct SpeechStandIn: Codable, Sendable, Equatable {
    public enum Permission: String, Codable, Sendable { case granted, denied, undetermined }

    public var inputs: [AudioDevice]?
    public var outputs: [AudioDevice]?
    public var systemInput: String?
    public var systemOutput: String?
    /// `granted` when it is missing.
    public var permission: Permission?
    /// A recording that plays the part of the microphone.
    public var recording: String?
    /// Words that dictation "hears", without recognition (the simulator has
    /// none).
    public var words: String?
    public var wordsPerSecond: Double?

    public init() {}

    static var path: String? { ProcessInfo.processInfo.environment["ACORN_SPEECH_STANDIN"].flatMap { $0.isEmpty ? nil : $0 } }

    /// The stand-in of this run, nil in a normal start. A file with a mistake
    /// gives an empty one: a check must never open the real microphone.
    public static var current: SpeechStandIn? {
        guard let path else { return nil }
        guard let raw = FileManager.default.contents(atPath: path), let s = try? JSONDecoder().decode(SpeechStandIn.self, from: raw) else { return SpeechStandIn() }
        return s
    }
}

/// Devices, the permission and what is heard, from the stand-in's file or set
/// by a test.
@MainActor
public class StandInHardware: AudioHardware {
    var onChange: (() -> Void)?
    public var state: SpeechStandIn {
        didSet { if state != oldValue { onChange?() } }
    }
    /// Follows the file. Nil: a test sets the state itself.
    private var task: Task<Void, Never>?

    /// Without a state it follows the file of this run.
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

    /// Who was not asked yet says yes.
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

/// A microphone that hears nothing (a stand-in without a recording).
@MainActor
final class SilentInput: DictationInput {
    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void, onFailure: @escaping @MainActor (any Error) -> Void) {}
    func restart() {}
    func stop() {}
}

/// Plays a recording into dictation as fast as a person speaks.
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
