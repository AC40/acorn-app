@preconcurrency import AVFoundation
import Foundation

/// Stands in for microphones, speakers and the microphone permission in test
/// runs: nothing is recorded and nothing makes a sound.
///
/// `ACORN_SPEECH_STANDIN` names a JSON file. Acorn reads it again when it
/// changes, so a test can pull out a headset while the app runs. In a normal
/// start the variable is not there and this does nothing.
public struct SpeechStandIn: Codable, Sendable, Equatable {
    public var inputs: [AudioDevice] = []
    public var outputs: [AudioDevice] = []
    public var systemInput: String?
    public var systemOutput: String?
    /// granted, denied or undetermined
    public var permission: String?
    /// A recording that plays the part of the microphone.
    public var recording: String?
    /// Words that dictation "hears", without recognition (the simulator has
    /// none).
    public var words: String?
    public var wordsPerSecond: Double?

    public init() {}

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        inputs = try c.decodeIfPresent([AudioDevice].self, forKey: .inputs) ?? []
        outputs = try c.decodeIfPresent([AudioDevice].self, forKey: .outputs) ?? []
        systemInput = try c.decodeIfPresent(String.self, forKey: .systemInput)
        systemOutput = try c.decodeIfPresent(String.self, forKey: .systemOutput)
        permission = try c.decodeIfPresent(String.self, forKey: .permission)
        recording = try c.decodeIfPresent(String.self, forKey: .recording)
        words = try c.decodeIfPresent(String.self, forKey: .words)
        wordsPerSecond = try c.decodeIfPresent(Double.self, forKey: .wordsPerSecond)
    }

    static var path: String? { ProcessInfo.processInfo.environment["ACORN_SPEECH_STANDIN"].flatMap { $0.isEmpty ? nil : $0 } }

    /// The stand-in of this run, nil in a normal start.
    public static var current: SpeechStandIn? {
        guard let path else { return nil }
        guard let raw = FileManager.default.contents(atPath: path), let s = try? JSONDecoder().decode(SpeechStandIn.self, from: raw) else { return SpeechStandIn() }
        return s
    }

    @MainActor var hardware: any AudioHardware { StandInHardware() }
}

/// Devices from the stand-in's file, or ones a test sets.
@MainActor
public final class StandInHardware: AudioHardware {
    public var onChange: (() -> Void)?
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
                guard let self else { return }
                if let now = SpeechStandIn.current, now != self.state { self.state = now }
            }
        }
    }

    isolated deinit { task?.cancel() }

    public func devices(_ direction: AudioDirection) -> [AudioDevice] { direction == .input ? state.inputs : state.outputs }

    public func current(_ direction: AudioDirection) -> AudioDevice? {
        let id = direction == .input ? state.systemInput : state.systemOutput
        return devices(direction).first { $0.id == id } ?? devices(direction).first
    }
}

/// Plays a recording into dictation as fast as a person speaks.
@MainActor
final class RecordedInput: DictationInput {
    private let url: URL
    private let pace: Double
    private var task: Task<Void, Never>?

    init(url: URL, pace: Double = 1) {
        self.url = url
        self.pace = pace
    }

    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void) throws {
        let file: AVAudioFile
        do { file = try AVAudioFile(forReading: url) } catch { throw SpeechProblem.microphoneFailed(error.localizedDescription) }
        let frames = AVAudioFrameCount(file.processingFormat.sampleRate / 10)
        let pace = pace
        task = Task {
            while !Task.isCancelled, let buffer = AVAudioPCMBuffer(pcmFormat: file.processingFormat, frameCapacity: frames),
                  (try? file.read(into: buffer, frameCount: frames)) != nil, buffer.frameLength > 0 {
                onBuffer(buffer)
                if pace > 0 { try? await Task.sleep(for: .seconds(0.1 / pace)) }
            }
        }
    }

    func restart() throws {}
    func stop() { task?.cancel() }
    /// Returns when the whole recording was played (tests).
    func played() async { await task?.value }
}
