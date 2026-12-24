#if os(macOS)
import CoreAudio
import Foundation

/// The microphone of a Mac: the one the user chose, else the one the call app
/// uses, else the system's. It follows when one is plugged in, taken away or
/// changed.
@MainActor
final class MacMicrophone: SoundSource {
    private let wanted: String?
    private let call: CallSound?
    private let queue = DispatchQueue(label: "app.acorn.recorder.microphone", qos: .userInteractive)
    private let system = CAListener(queue: .main)
    private let own = CAListener(queue: .main)
    private var reader: DeviceReader?
    private var device: AudioObjectID?
    private var name: String?
    private var sound: (@Sendable (Sound) -> Void)?
    private var news: (@Sendable (SourceNews) -> Void)?
    private var change: Task<Void, Never>?

    init(id: String?, for call: CallSound?) { wanted = id; self.call = call }

    var health: SoundHealth { SoundHealth(playing: reader != nil, heard: true, waiting: false) }

    func start(sound: @escaping @Sendable (Sound) -> Void, news: @escaping @Sendable (SourceNews) -> Void) throws {
        self.sound = sound
        self.news = news
        try open()
        for s in [kAudioHardwarePropertyDefaultInputDevice, kAudioHardwarePropertyDevices, kAudioHardwarePropertyProcessObjectList] {
            system.add(CA.system, s) { [weak self] in MainActor.assumeIsolated { self?.look() } }
        }
    }

    func restart() throws {
        close()
        try open()
    }

    func stop() {
        change?.cancel()
        system.removeAll()
        close()
        (sound, news) = (nil, nil)
    }

    /// The best microphone now.
    private func pick() -> AudioObjectID? {
        if let wanted, let d = CA.device(uid: wanted), CA.isAlive(d), CA.hasInput(d) { return d }
        // The one of the call. (Opening the microphone of a headset that the call
        // does not use would make the sound of the call worse.)
        if wanted == nil, call != nil {
            let devices = callProcesses().filter(\.input).flatMap(\.inputDevices)
            // Not the inner devices that echo cancelling makes for itself.
            if let d = devices.first(where: { CA.isAlive($0) && CA.hasInput($0) && CA.value($0, kAudioDevicePropertyTransportType, UInt32(0)) != kAudioDeviceTransportTypeAggregate }) { return d }
        }
        return CA.defaultDevice(input: true).flatMap { CA.isAlive($0) && CA.hasInput($0) ? $0 : nil }
    }

    private func callProcesses() -> [AudioProcess] {
        switch call {
        case .app(let id): AudioProcess.all().filter { $0.app == id }
        case .everything: AudioProcess.all().filter { CallApps.call(app: $0.app, name: $0.name) != nil }
        case nil: []
        }
    }

    private func open() throws {
        guard let sound else { return }
        guard let d = pick() else { throw RecorderProblem.noMicrophone }
        do { reader = try DeviceReader(d, queue: queue, onSound: sound) } catch {
            throw RecorderProblem.microphoneFailed((error as? RecorderProblem)?.recoverySuggestion ?? error.localizedDescription)
        }
        device = d
        let label = CA.string(d, kAudioObjectPropertyName) ?? ""
        if let name, name != label { news?(.device(label)) }
        name = label
        // A headset that starts a call changes its rate and its channels.
        for (s, scope) in [(kAudioDevicePropertyNominalSampleRate, kAudioObjectPropertyScopeGlobal), (kAudioDevicePropertyStreamConfiguration, kAudioDevicePropertyScopeInput), (kAudioDevicePropertyDeviceIsAlive, kAudioObjectPropertyScopeGlobal)] {
            own.add(d, s, scope) { [weak self] in MainActor.assumeIsolated { self?.look(changed: true) } }
        }
        // Another microphone was chosen inside the call app.
        if wanted == nil {
            for p in callProcesses() {
                own.add(p.object, kAudioProcessPropertyIsRunningInput) { [weak self] in MainActor.assumeIsolated { self?.look() } }
                own.add(p.object, kAudioProcessPropertyDevices, kAudioDevicePropertyScopeInput) { [weak self] in MainActor.assumeIsolated { self?.look() } }
            }
        }
        let tell: @Sendable () -> Void = { [weak self] in MainActor.assumeIsolated { self?.tellMute() } }
        own.add(d, kAudioDevicePropertyMute, kAudioDevicePropertyScopeInput, tell)
        tellMute()
    }

    private func tellMute() {
        guard let device else { return }
        news?(.muted(CA.value(device, kAudioDevicePropertyMute, kAudioDevicePropertyScopeInput, UInt32(0)).map { $0 != 0 }))
    }

    private func close() {
        own.removeAll()
        reader?.stop()
        reader = nil
        device = nil
    }

    /// Several changes come at once: they count as one.
    private func look(changed: Bool = false) {
        let again = changed || mustOpen
        mustOpen = again
        change?.cancel()
        change = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(300))
            guard let self, !Task.isCancelled, sound != nil else { return }
            guard mustOpen || pick() != device else { return }
            mustOpen = false
            do { try restart() } catch { news?(.lost) }
        }
    }
    private var mustOpen = false
}
#endif
