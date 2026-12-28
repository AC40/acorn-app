#if os(macOS)
import CoreAudio
import Foundation

@MainActor
public final class CallWatcher {
    private var detector = CallDetector()
    private let system = CAListener(queue: .main)
    private var processes: [AudioObjectID: CAListener] = [:]
    private var microphone = CAListener(queue: .main)
    private var timer: Task<Void, Never>?
    private var soon: Task<Void, Never>?
    private var listeners: [UUID: AsyncStream<CallEvent>.Continuation] = [:]
    private var owners: [AudioObjectID: (app: String, name: String)] = [:]
    public private(set) var isRunning = false

    public private(set) var calls: [DetectedCall] = []

    public init() {}

    public func events() -> AsyncStream<CallEvent> {
        let id = UUID()
        let (stream, out) = AsyncStream<CallEvent>.makeStream(bufferingPolicy: .bufferingNewest(50))
        listeners[id] = out
        out.onTermination = { [weak self] _ in Task { @MainActor in self?.listeners[id] = nil } }
        for c in calls { out.yield(.started(c)) }
        return stream
    }

    public func start() {
        guard !isRunning else { return }
        isRunning = true
        system.add(CA.system, kAudioHardwarePropertyProcessObjectList) { [weak self] in MainActor.assumeIsolated { self?.list() } }
        system.add(CA.system, kAudioHardwarePropertyDefaultInputDevice) { [weak self] in MainActor.assumeIsolated { self?.watchMicrophone() } }
        watchMicrophone()
        list()
    }

    public func stop() {
        isRunning = false
        system.removeAll()
        microphone.removeAll()
        processes = [:]
        owners = [:]
        timer?.cancel()
        soon?.cancel()
        detector = CallDetector()
        calls = []
    }

    private func watchMicrophone() {
        microphone.removeAll()
        if let d = CA.defaultDevice(input: true) {
            microphone.add(d, kAudioDevicePropertyDeviceIsRunningSomewhere) { [weak self] in MainActor.assumeIsolated { self?.look() } }
        }
    }

    private func list() {
        let now = Set(CA.ids(CA.system, kAudioHardwarePropertyProcessObjectList))
        for id in processes.keys where !now.contains(id) { processes[id] = nil; owners[id] = nil }
        for id in now where processes[id] == nil {
            let l = CAListener(queue: .main)
            processes[id] = l
            guard let p = AudioProcess.read(id) else { continue }
            owners[id] = (p.app, p.name)
            guard CallApps.call(app: p.app, name: p.name) != nil else { continue }
            for s in [kAudioProcessPropertyIsRunningInput, kAudioProcessPropertyIsRunningOutput] {
                l.add(id, s) { [weak self] in MainActor.assumeIsolated { self?.look() } }
            }
        }
        look()
    }

    private func look() {
        soon?.cancel()
        soon = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(200))
            if !Task.isCancelled { self?.decide() }
        }
    }

    private func decide() {
        guard isRunning else { return }
        let apps = owners.map { id, o in
            CallDetector.App(app: o.app, name: o.name,
                             input: CA.value(id, kAudioProcessPropertyIsRunningInput, UInt32(0)) == 1,
                             output: CA.value(id, kAudioProcessPropertyIsRunningOutput, UInt32(0)) == 1)
        }
        let now = Double(clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW)) / 1e9
        let (events, next) = detector.update(apps, now: now)
        calls = detector.calls
        for e in events { for l in listeners.values { l.yield(e) } }
        timer?.cancel()
        let wait = min(next.map { $0 - now } ?? .infinity, calls.isEmpty ? .infinity : 20)
        guard wait.isFinite else { return }
        timer = Task { [weak self] in
            try? await Task.sleep(for: .seconds(max(0.2, wait) + 0.05), tolerance: .milliseconds(500))
            if !Task.isCancelled { self?.decide() }
        }
    }
}
#endif
