#if os(macOS)
import AppKit
import CoreAudio
import Foundation

/// Reading Core Audio objects. None of this opens a device or needs a permission.
enum CA {
    static let system = AudioObjectID(kAudioObjectSystemObject)

    static func address(_ s: AudioObjectPropertySelector, _ scope: AudioObjectPropertyScope = kAudioObjectPropertyScopeGlobal) -> AudioObjectPropertyAddress {
        AudioObjectPropertyAddress(mSelector: s, mScope: scope, mElement: kAudioObjectPropertyElementMain)
    }

    static func value<T: BitwiseCopyable>(_ id: AudioObjectID, _ s: AudioObjectPropertySelector, _ scope: AudioObjectPropertyScope, _ start: T) -> T? {
        var a = address(s, scope), v = start, size = UInt32(MemoryLayout<T>.size)
        return AudioObjectGetPropertyData(id, &a, 0, nil, &size, &v) == noErr ? v : nil
    }

    static func value<T: BitwiseCopyable>(_ id: AudioObjectID, _ s: AudioObjectPropertySelector, _ start: T) -> T? {
        value(id, s, kAudioObjectPropertyScopeGlobal, start)
    }

    static func ids(_ id: AudioObjectID, _ s: AudioObjectPropertySelector, _ scope: AudioObjectPropertyScope = kAudioObjectPropertyScopeGlobal) -> [AudioObjectID] {
        var a = address(s, scope), size: UInt32 = 0
        guard AudioObjectGetPropertyDataSize(id, &a, 0, nil, &size) == noErr, size > 0 else { return [] }
        var out = [AudioObjectID](repeating: 0, count: Int(size) / MemoryLayout<AudioObjectID>.size)
        guard AudioObjectGetPropertyData(id, &a, 0, nil, &size, &out) == noErr else { return [] }
        return Array(out.prefix(Int(size) / MemoryLayout<AudioObjectID>.size))
    }

    static func string(_ id: AudioObjectID, _ s: AudioObjectPropertySelector) -> String? {
        var a = address(s), v: Unmanaged<CFString>?, size = UInt32(MemoryLayout<Unmanaged<CFString>?>.size)
        guard AudioObjectGetPropertyData(id, &a, 0, nil, &size, &v) == noErr else { return nil }
        return v?.takeRetainedValue() as String?
    }

    static func device(uid: String) -> AudioObjectID? {
        var a = address(kAudioHardwarePropertyTranslateUIDToDevice), name = uid as CFString, id = AudioObjectID(0), size = UInt32(MemoryLayout<AudioObjectID>.size)
        let status = withUnsafeMutablePointer(to: &name) { AudioObjectGetPropertyData(system, &a, UInt32(MemoryLayout<CFString>.size), $0, &size, &id) }
        return status == noErr && id != 0 ? id : nil
    }

    static func ownProcess() -> AudioObjectID? {
        var a = address(kAudioHardwarePropertyTranslatePIDToProcessObject), pid = getpid(), id = AudioObjectID(0), size = UInt32(MemoryLayout<AudioObjectID>.size)
        return AudioObjectGetPropertyData(system, &a, UInt32(MemoryLayout<pid_t>.size), &pid, &size, &id) == noErr && id != 0 ? id : nil
    }

    static func defaultDevice(input: Bool) -> AudioObjectID? {
        value(system, input ? kAudioHardwarePropertyDefaultInputDevice : kAudioHardwarePropertyDefaultOutputDevice, AudioObjectID(0)).flatMap { $0 == 0 ? nil : $0 }
    }

    static func isAlive(_ id: AudioObjectID) -> Bool { value(id, kAudioDevicePropertyDeviceIsAlive, UInt32(0)) == 1 }
    static func hasInput(_ id: AudioObjectID) -> Bool { !ids(id, kAudioDevicePropertyStreams, kAudioDevicePropertyScopeInput).isEmpty }
}

/// Listens to properties until it goes away.
final class CAListener: @unchecked Sendable {
    private var items: [(AudioObjectID, AudioObjectPropertyAddress, AudioObjectPropertyListenerBlock)] = []
    private let queue: DispatchQueue

    init(queue: DispatchQueue) { self.queue = queue }

    @discardableResult
    func add(_ id: AudioObjectID, _ s: AudioObjectPropertySelector, _ scope: AudioObjectPropertyScope = kAudioObjectPropertyScopeGlobal, _ run: @escaping @Sendable () -> Void) -> Bool {
        var a = CA.address(s, scope)
        guard AudioObjectHasProperty(id, &a) else { return false }
        let block: AudioObjectPropertyListenerBlock = { _, _ in run() }
        guard AudioObjectAddPropertyListenerBlock(id, &a, queue, block) == noErr else { return false }
        items.append((id, a, block))
        return true
    }

    func remove(_ id: AudioObjectID) {
        for (i, a, b) in items where i == id { var a = a; AudioObjectRemovePropertyListenerBlock(i, &a, queue, b) }
        items.removeAll { $0.0 == id }
    }

    func removeAll() {
        for (i, a, b) in items { var a = a; AudioObjectRemovePropertyListenerBlock(i, &a, queue, b) }
        items = []
    }

    deinit { removeAll() }
}

/// A process that uses sound, with the app it belongs to.
struct AudioProcess: Equatable, Sendable {
    var object: AudioObjectID
    var pid: pid_t
    /// The app a person knows: for a helper of a browser it is the browser.
    var app: String
    var name: String
    var input: Bool
    var output: Bool

    /// All of them now.
    static func all() -> [AudioProcess] { CA.ids(CA.system, kAudioHardwarePropertyProcessObjectList).compactMap(read) }

    static func read(_ id: AudioObjectID) -> AudioProcess? {
        guard let pid = CA.value(id, kAudioProcessPropertyPID, pid_t(0)), pid > 0 else { return nil }
        let owner = AppOwner.of(pid, bundle: CA.string(id, kAudioProcessPropertyBundleID) ?? "")
        return AudioProcess(object: id, pid: pid, app: owner.bundle, name: owner.name,
                            input: CA.value(id, kAudioProcessPropertyIsRunningInput, UInt32(0)) == 1,
                            output: CA.value(id, kAudioProcessPropertyIsRunningOutput, UInt32(0)) == 1)
    }

    /// The microphones a process uses.
    var inputDevices: [AudioObjectID] { CA.ids(object, kAudioProcessPropertyDevices, kAudioDevicePropertyScopeInput) }
}

/// Finds the app of a helper process: Chrome's sound is in "Google Chrome
/// Helper", Safari's in a process of WebKit.
enum AppOwner {
    private typealias Responsible = @convention(c) (pid_t) -> pid_t
    private static let responsible: Responsible? = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "responsibility_get_pid_responsible_for_pid").map { unsafeBitCast($0, to: Responsible.self) }

    static func of(_ pid: pid_t, bundle: String) -> (bundle: String, name: String) {
        for p in [responsible?(pid) ?? pid, pid] where p > 0 {
            // The outermost app around the program.
            if let path = path(p), let url = outermost(path), let b = Bundle(url: url), let id = b.bundleIdentifier {
                return (id, name(b, url))
            }
            if let app = NSRunningApplication(processIdentifier: p), let id = app.bundleIdentifier {
                return (id, app.localizedName ?? id)
            }
        }
        return (bundle, bundle)
    }

    static func outermost(_ path: String) -> URL? {
        guard let r = path.range(of: ".app/") else { return nil }
        return URL(filePath: String(path[..<r.lowerBound]) + ".app")
    }

    private static func name(_ b: Bundle, _ url: URL) -> String {
        let keys = ["CFBundleDisplayName", "CFBundleName"]
        for k in keys { if let n = b.localizedInfoDictionary?[k] as? String ?? b.infoDictionary?[k] as? String, !n.isEmpty { return n } }
        return url.deletingPathExtension().lastPathComponent
    }

    private static func path(_ pid: pid_t) -> String? {
        var buffer = [CChar](repeating: 0, count: 4 * Int(MAXPATHLEN))
        let n = proc_pidpath(pid, &buffer, UInt32(buffer.count))
        return n > 0 ? String(decoding: buffer.prefix(Int(n)).map { UInt8(bitPattern: $0) }, as: UTF8.self) : nil
    }
}

/// Reads the sound that comes in from one device, with Core Audio's own time
/// stamps, on a queue (not on the real-time thread, which must never wait).
final class DeviceReader: @unchecked Sendable {
    private let device: AudioObjectID
    private var proc: AudioDeviceIOProcID?
    private var used: Set<Int> = []

    /// `last`: only the last buffer (a tap comes after the streams of a device).
    init(_ device: AudioObjectID, last: Bool = false, queue: DispatchQueue, onSound: @escaping @Sendable (Sound) -> Void) throws {
        self.device = device
        guard let rate = CA.value(device, kAudioDevicePropertyNominalSampleRate, Double(0)), rate > 0 else {
            throw RecorderProblem.soundFailed("The device gives no sample rate.")
        }
        // The way from the air to the first sample, as the device tells it.
        let latency = Double(CA.value(device, kAudioDevicePropertyLatency, kAudioDevicePropertyScopeInput, UInt32(0)) ?? 0) / rate
        let status = AudioDeviceCreateIOProcIDWithBlock(&proc, device, queue) { [weak self] now, input, time, _, _ in
            guard let self else { return }
            let list = UnsafeMutableAudioBufferListPointer(UnsafeMutablePointer(mutating: input))
            guard let b = last ? list.last : list.first(where: { $0.mData != nil }), let data = b.mData, b.mNumberChannels > 0 else { return }
            let channels = Int(b.mNumberChannels), frames = Int(b.mDataByteSize) / 4 / channels
            guard frames > 0 else { return }
            let samples = PCM.mono(data.assumingMemoryBound(to: Float.self), frames: frames, channels: channels, used: &self.used)
            let t = time.pointee.mFlags.contains(.hostTimeValid) ? time.pointee : now.pointee
            onSound(Sound(samples: samples, rate: rate, host: t.mFlags.contains(.hostTimeValid) ? AVAudioTimeSeconds(t.mHostTime) - latency : nil))
        }
        guard status == noErr, let proc else { throw RecorderProblem.soundFailed("Core Audio error \(status).") }
        let started = AudioDeviceStart(device, proc)
        guard started == noErr else {
            AudioDeviceDestroyIOProcID(device, proc)
            self.proc = nil
            throw RecorderProblem.soundFailed("Core Audio error \(started).")
        }
    }

    func stop() {
        guard let proc else { return }
        AudioDeviceStop(device, proc)
        AudioDeviceDestroyIOProcID(device, proc)
        self.proc = nil
    }

    deinit { stop() }
}

import AVFAudio
private func AVAudioTimeSeconds(_ host: UInt64) -> Double { AVAudioTime.seconds(forHostTime: host) }
#endif
