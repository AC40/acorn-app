#if os(macOS)
import CoreAudio
import Foundation

/// Notices when a call starts and ends on this Mac: another app begins to use
/// the microphone. It opens no device and needs no permission. The system tells
/// it about changes; it does not look again and again. While a call goes on it
/// also looks every 20 seconds, in case a change was not told.
@MainActor
public final class CallWatcher {
    private var detector = CallDetector()
    private let system = CAListener(queue: .main)
    private var processes: [AudioObjectID: CAListener] = [:]
    private var microphone = CAListener(queue: .main)
    private var timer: Task<Void, Never>?
    private var soon: Task<Void, Never>?
    private var listeners: [UUID: AsyncStream<CallEvent>.Continuation] = [:]
    private var owners: [AudioObjectID: (pid: pid_t, app: String, name: String)] = [:]
    public private(set) var isRunning = false

    /// The calls that go on now.
    public private(set) var calls: [DetectedCall] = []

    public init() {}

    /// Starts and ends of calls. Also gives the calls that go on already.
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

    /// Any app that opens or closes the system's microphone.
    private func watchMicrophone() {
        microphone.removeAll()
        if let d = CA.defaultDevice(input: true) {
            microphone.add(d, kAudioDevicePropertyDeviceIsRunningSomewhere) { [weak self] in MainActor.assumeIsolated { self?.look() } }
        }
    }

    /// The processes with sound changed.
    private func list() {
        let now = Set(CA.ids(CA.system, kAudioHardwarePropertyProcessObjectList))
        for id in processes.keys where !now.contains(id) { processes[id] = nil; owners[id] = nil }
        for id in now where processes[id] == nil {
            let l = CAListener(queue: .main)
            processes[id] = l
            guard let p = AudioProcess.read(id) else { continue }
            owners[id] = (p.pid, p.app, p.name)
            // Only apps that make calls are listened to.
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
        // This clock also runs on while the Mac sleeps.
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
