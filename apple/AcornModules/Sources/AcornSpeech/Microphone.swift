@preconcurrency import AVFoundation
import Foundation

/// Where dictation gets its sound from.
@MainActor
protocol DictationInput: AnyObject {
    /// Starts and calls `onBuffer` on any thread.
    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void) throws
    /// Goes on with the microphone that is chosen now.
    func restart() throws
    func stop()
}

/// The microphone permission.
public enum MicrophonePermission {
    public enum Status: Sendable, Equatable { case granted, denied, undetermined }

    @MainActor
    public static var status: Status {
        if let s = SpeechStandIn.current {
            return s.permission == "denied" ? .denied : s.permission == "undetermined" ? .undetermined : .granted
        }
        switch AVAudioApplication.shared.recordPermission {
        case .granted: return .granted
        case .denied: return .denied
        default: return .undetermined
        }
    }

    /// Asks when nobody has asked before.
    @MainActor
    static func ask() async throws {
        switch status {
        case .granted: return
        case .denied: throw SpeechProblem.microphoneDenied
        case .undetermined:
            if SpeechStandIn.current != nil { return }
            if await !AVAudioApplication.requestRecordPermission() { throw SpeechProblem.microphoneDenied }
        }
    }
}

/// The real microphone: the one chosen in `AudioDevices`.
@MainActor
final class Microphone: DictationInput {
    private let devices: AudioDevices
    private var engine: AVAudioEngine?
    private var onBuffer: (@Sendable (AVAudioPCMBuffer) -> Void)?
    private var token: (any NSObjectProtocol)?

    init(devices: AudioDevices) { self.devices = devices }

    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void) throws {
        self.onBuffer = onBuffer
        #if os(iOS)
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(.playAndRecord, mode: .default, options: [.duckOthers, .allowBluetoothHFP, .defaultToSpeaker])
            try session.setActive(true)
        } catch { throw SpeechProblem.microphoneFailed(error.localizedDescription) }
        SystemAudioHardware.apply(devices)
        devices.refresh()
        #endif
        try run()
    }

    func restart() throws {
        guard onBuffer != nil else { return }
        close()
        #if os(iOS)
        SystemAudioHardware.apply(devices)
        #endif
        try run()
    }

    func stop() {
        close()
        onBuffer = nil
        #if os(iOS)
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        #endif
    }

    private func run() throws {
        guard let onBuffer else { return }
        let engine = AVAudioEngine()
        let input = engine.inputNode
        #if os(macOS)
        if devices.inputs.isEmpty { throw SpeechProblem.noMicrophone }
        if let device = devices.resolution(.input).device, var number = SystemAudioHardware.number(of: device.id), let unit = input.audioUnit {
            AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, 0, &number, UInt32(MemoryLayout<AudioDeviceID>.size))
        }
        #endif
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else { throw SpeechProblem.noMicrophone }
        Self.tap(input, format, onBuffer)
        engine.prepare()
        do { try engine.start() } catch { throw SpeechProblem.microphoneFailed(error.localizedDescription) }
        self.engine = engine
        // The system changed the device under us (a headset was plugged in).
        token = NotificationCenter.default.addObserver(forName: .AVAudioEngineConfigurationChange, object: engine, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self, self.engine?.isRunning == false else { return }
                try? self.restart()
            }
        }
    }

    /// Outside the main actor: the tap is called on the audio thread.
    private nonisolated static func tap(_ node: AVAudioInputNode, _ format: AVAudioFormat, _ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void) {
        node.installTap(onBus: 0, bufferSize: 4096, format: format) { buffer, _ in onBuffer(buffer) }
    }

    private func close() {
        if let token { NotificationCenter.default.removeObserver(token) }
        token = nil
        engine?.inputNode.removeTap(onBus: 0)
        engine?.stop()
        engine = nil
    }
}
