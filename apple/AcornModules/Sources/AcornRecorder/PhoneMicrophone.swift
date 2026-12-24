#if os(iOS)
@preconcurrency import AVFoundation
import Foundation
import UIKit

/// The microphone of the iPhone. It goes on while the phone is locked (the app
/// has the background mode `audio`).
@MainActor
final class PhoneMicrophone: SoundSource {
    private let wanted: String?
    private var engine: AVAudioEngine?
    private var tokens: [any NSObjectProtocol] = []
    private var sound: (@Sendable (Sound) -> Void)?
    private var news: (@Sendable (SourceNews) -> Void)?
    private var name: String?
    private var interrupted = false

    init(id: String?) { wanted = id }

    var health: SoundHealth { SoundHealth(playing: engine?.isRunning == true, heard: true, waiting: false) }

    func start(sound: @escaping @Sendable (Sound) -> Void, news: @escaping @Sendable (SourceNews) -> Void) throws {
        self.sound = sound
        self.news = news
        close()
        try open()
        if tokens.isEmpty { listen() }
    }

    func restart() throws {
        close()
        try open()
    }

    func stop() {
        for t in tokens { NotificationCenter.default.removeObserver(t) }
        tokens = []
        close()
        (sound, news) = (nil, nil)
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func open() throws {
        guard let sound else { return }
        let session = AVAudioSession.sharedInstance()
        do {
            // Mixing: the sound of another app does not end the recording, and
            // iOS lets it go on from the background after a phone call.
            try session.setCategory(.playAndRecord, mode: .default, options: [.mixWithOthers, .allowBluetoothHFP, .defaultToSpeaker])
            try session.setAllowHapticsAndSystemSoundsDuringRecording(true)
            try session.setActive(true)
        } catch { throw RecorderProblem.microphoneFailed(error.localizedDescription) }
        // People in a room are heard best by the phone itself, not by the
        // headset in somebody's ear.
        let inputs = session.availableInputs ?? []
        try? session.setPreferredInput(inputs.first { $0.uid == wanted } ?? inputs.first { $0.portType == .builtInMic })

        let engine = AVAudioEngine()
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else { throw RecorderProblem.noMicrophone }
        Self.tap(input, format, latency: session.inputLatency, sound)
        engine.prepare()
        do { try engine.start() } catch { throw RecorderProblem.microphoneFailed(error.localizedDescription) }
        self.engine = engine
        interrupted = false
        let label = session.currentRoute.inputs.first?.portName ?? ""
        if let name, name != label { news?(.device(label)) }
        name = label
        news?(.muted(AVAudioApplication.shared.isInputMuted))
    }

    /// Outside the main actor: the tap is called on another thread.
    private nonisolated static func tap(_ node: AVAudioInputNode, _ format: AVAudioFormat, latency: Double, _ sound: @escaping @Sendable (Sound) -> Void) {
        nonisolated(unsafe) var used: Set<Int> = []
        node.installTap(onBus: 0, bufferSize: 4800, format: format) { b, time in
            guard let p = b.floatChannelData, b.frameLength > 0 else { return }
            // Not interleaved: the first channel is the microphone.
            let s = PCM.mono(p[0], frames: Int(b.frameLength), channels: 1, used: &used)
            sound(Sound(samples: s, rate: b.format.sampleRate, host: time.isHostTimeValid ? AVAudioTime.seconds(forHostTime: time.hostTime) - latency : nil))
        }
    }

    private func close() {
        engine?.inputNode.removeTap(onBus: 0)
        engine?.stop()
        engine = nil
    }

    private func listen() {
        func on(_ name: Notification.Name, _ object: Any? = nil, _ run: @escaping @MainActor (_ type: UInt?, _ options: UInt?) -> Void) {
            tokens.append(NotificationCenter.default.addObserver(forName: name, object: object, queue: .main) { n in
                let type = (n.userInfo?[AVAudioSessionInterruptionTypeKey] ?? n.userInfo?[AVAudioSessionRouteChangeReasonKey]) as? UInt
                let options = n.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt
                MainActor.assumeIsolated { run(type, options) }
            })
        }
        on(AVAudioSession.interruptionNotification) { [weak self] type, _ in
            guard let self else { return }
            if type == AVAudioSession.InterruptionType.began.rawValue {
                interrupted = true
                close()
                news?(.interrupted)
            } else if interrupted {
                // Also without "should resume": that hint is for players.
                news?(.interruptionOver)
            }
        }
        // The end of an interruption is not always told while Acorn sleeps.
        on(UIApplication.didBecomeActiveNotification) { [weak self] _, _ in
            guard let self, interrupted else { return }
            news?(.interruptionOver)
        }
        on(AVAudioSession.routeChangeNotification) { [weak self] reason, _ in
            guard let self, !interrupted, engine != nil else { return }
            let r = reason.flatMap(AVAudioSession.RouteChangeReason.init)
            if r == .newDeviceAvailable || r == .oldDeviceUnavailable || engine?.isRunning == false { again() }
        }
        on(AVAudioSession.mediaServicesWereResetNotification) { [weak self] _, _ in self?.again() }
        on(.AVAudioEngineConfigurationChange) { [weak self] _, _ in
            guard let self, !interrupted, engine?.isRunning == false else { return }
            again()
        }
        on(AVAudioApplication.inputMuteStateChangeNotification) { [weak self] _, _ in
            self?.news?(.muted(AVAudioApplication.shared.isInputMuted))
        }
    }

    private func again() { do { try restart() } catch { news?(.lost) } }
}
#endif
