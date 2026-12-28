#if os(macOS)
import CoreAudio
import Foundation

@MainActor
package final class CallSoundTap: SoundSource {
    private enum Target: Equatable { case app(String), everything, process(pid_t) }
    private let what: Target
    private let mute: Bool
    private let queue = DispatchQueue(label: "app.acorn.recorder.sound", qos: .userInteractive)
    private let system = CAListener(queue: .main)
    private let own = CAListener(queue: .main)
    private var tap: AudioObjectID?
    private var device: AudioObjectID?
    private var reader: DeviceReader?
    private var description: CATapDescription?
    private var processes: [AudioObjectID] = []
    private let heard = Flag()
    private var appWasThere = false
    private var appIsThere = false
    private var sound: (@Sendable (Sound) -> Void)?
    private var news: (@Sendable (SourceNews) -> Void)?
    private var change: Task<Void, Never>?
    /// A device of only the tap is enough. Should such a one stay silent, the
    /// next try gives it the output of the Mac as its clock.
    private var withOutput = false
    private var opened = 0.0
    private var waiting = false

    init(_ sound: CallSound) {
        what = switch sound {
        case .app(let id): .app(id)
        case .everything: .everything
        }
        mute = false
    }

    package init(muted process: pid_t) { what = .process(process); mute = true }

    private var looked: (at: Double, playing: Bool) = (-10, false)

    package var health: SoundHealth {
        if heard.isSet { return SoundHealth(playing: true, heard: true, waiting: waiting) }
        let now = HostClock.real.now()
        if now - looked.at >= 2 { looked = (now, playsNow()) }
        return SoundHealth(playing: looked.playing, heard: false, waiting: waiting)
    }

    private func playsNow() -> Bool {
        let own = CA.ownProcess()
        return AudioProcess.all().contains { p in
            guard p.output, p.object != own else { return false }
            return switch what {
            case .app(let id): p.app == id
            case .process(let pid): p.pid == pid
            case .everything: true
            }
        }
    }

    package func start(sound: @escaping @Sendable (Sound) -> Void, news: @escaping @Sendable (SourceNews) -> Void) throws {
        self.sound = { [heard] s in
            if !heard.isSet, s.samples.contains(where: { $0 != 0 }) { heard.set() }
            sound(s)
        }
        self.news = news
        system.add(CA.system, kAudioHardwarePropertyProcessObjectList) { [weak self] in MainActor.assumeIsolated { self?.look() } }
        system.add(CA.system, kAudioHardwarePropertyDefaultOutputDevice) { [weak self] in
            MainActor.assumeIsolated { if self?.withOutput == true { self?.look(changed: true) } }
        }
        try open()
    }

    package func restart() throws {
        if reader != nil, HostClock.real.now() - opened > 2, !gave.isSet { withOutput.toggle() }
        close()
        try open()
    }
    private var gave = Flag()

    package func stop() {
        change?.cancel()
        system.removeAll()
        close()
        (sound, news) = (nil, nil)
    }

    private func find() -> [AudioObjectID] {
        switch what {
        case .process(let pid): return AudioProcess.all().filter { $0.pid == pid }.map(\.object)
        case .app(let id): return AudioProcess.all().filter { $0.app == id }.map(\.object).sorted()
        case .everything:
            let app = Bundle.main.bundleIdentifier ?? ""
            return AudioProcess.all().filter { $0.pid == getpid() || (!app.isEmpty && $0.app == app) }.map(\.object).sorted()
        }
    }

    private func open() throws {
        guard let sound else { return }
        processes = find()
        if case .app = what { tellApp(!processes.isEmpty) }
        waiting = processes.isEmpty && what != .everything
        if waiting { return }
        let d = what == .everything ? CATapDescription(stereoGlobalTapButExcludeProcesses: processes) : CATapDescription(stereoMixdownOfProcesses: processes)
        d.name = "Acorn"
        d.uuid = UUID()
        d.isPrivate = true
        d.muteBehavior = mute ? .muted : .unmuted
        d.isProcessRestoreEnabled = true
        var t = AudioObjectID(0)
        let status = AudioHardwareCreateProcessTap(d, &t)
        guard status == noErr, t != 0 else { throw RecorderProblem.soundFailed(String(localized: "Core Audio error \(String(status)).")) }
        tap = t
        description = d
        do {
            var parts: [String: Any] = [
                kAudioAggregateDeviceNameKey: "Acorn call sound",
                kAudioAggregateDeviceUIDKey: "app.acorn.recorder.\(UUID().uuidString)",
                kAudioAggregateDeviceIsPrivateKey: true,
                kAudioAggregateDeviceIsStackedKey: false,
                kAudioAggregateDeviceTapAutoStartKey: false,
                kAudioAggregateDeviceTapListKey: [[kAudioSubTapUIDKey: d.uuid.uuidString, kAudioSubTapDriftCompensationKey: withOutput]],
            ]
            if withOutput, let o = CA.defaultDevice(input: false), let uid = CA.string(o, kAudioDevicePropertyDeviceUID) {
                parts[kAudioAggregateDeviceMainSubDeviceKey] = uid
                parts[kAudioAggregateDeviceSubDeviceListKey] = [[kAudioSubDeviceUIDKey: uid]]
            }
            var a = AudioObjectID(0)
            let made = AudioHardwareCreateAggregateDevice(parts as CFDictionary, &a)
            guard made == noErr, a != 0 else { throw RecorderProblem.soundFailed(String(localized: "Core Audio error \(String(made)).")) }
            device = a
            let gave = Flag()
            self.gave = gave
            opened = HostClock.real.now()
            reader = try DeviceReader(a, last: true, queue: queue) { s in gave.set(); sound(s) }
            own.add(t, kAudioTapPropertyFormat) { [weak self] in MainActor.assumeIsolated { self?.look(changed: true) } }
            own.add(a, kAudioDevicePropertyNominalSampleRate) { [weak self] in MainActor.assumeIsolated { self?.look(changed: true) } }
        } catch {
            close()
            throw error
        }
    }

    private func close() {
        own.removeAll()
        reader?.stop()
        reader = nil
        if let device { AudioHardwareDestroyAggregateDevice(device) }
        if let tap { AudioHardwareDestroyProcessTap(tap) }
        (device, tap, description) = (nil, nil, nil)
    }

    private func tellApp(_ there: Bool) {
        if appWasThere, there != appIsThere { news?(there ? .appBack : .appQuit) }
        appIsThere = there
        appWasThere = appWasThere || there
    }

    private var mustOpen = false
    private func look(changed: Bool = false) {
        mustOpen = mustOpen || changed
        change?.cancel()
        change = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(300))
            guard let self, !Task.isCancelled, sound != nil else { return }
            let now = find()
            if case .app = what { tellApp(!now.isEmpty) }
            if !mustOpen, now == processes { return }
            if !mustOpen, !now.isEmpty || what == .everything, let tap, let description {
                description.processes = now
                var a = CA.address(kAudioTapPropertyDescription)
                var d = Unmanaged.passUnretained(description)
                if AudioObjectSetPropertyData(tap, &a, 0, nil, UInt32(MemoryLayout<Unmanaged<CATapDescription>>.size), &d) == noErr {
                    processes = now
                    return
                }
            }
            mustOpen = false
            close()
            do { try open() } catch { news?(.lost) }
        }
    }
}

final class Flag: @unchecked Sendable {
    private let lock = NSLock()
    private var on = false
    var isSet: Bool { lock.withLock { on } }
    func set() { lock.withLock { on = true } }
}
#endif
