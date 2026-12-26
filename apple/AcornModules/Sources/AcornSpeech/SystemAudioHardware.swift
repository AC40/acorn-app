import Foundation
#if os(macOS)
import CoreAudio

/// The Mac's microphones and speakers, from Core Audio. Reading the list
/// opens no microphone and needs no permission.
@MainActor
public final class SystemAudioHardware: AudioHardware {
    public var onChange: (() -> Void)?
    private var blocks: [(AudioObjectPropertyAddress, AudioObjectPropertyListenerBlock)] = []
    private var pending: Task<Void, Never>?

    /// The first question to Core Audio in a process takes a tenth of a second.
    /// Asked beside the main thread at the start, before a chat asks for the
    /// microphones.
    public nonisolated static func warmUp() {
        Task.detached(priority: .userInitiated) {
            var address = address(kAudioHardwarePropertyDevices)
            var size: UInt32 = 0
            AudioObjectGetPropertyDataSize(AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size)
        }
    }

    public init() {
        for selector in [kAudioHardwarePropertyDevices, kAudioHardwarePropertyDefaultInputDevice, kAudioHardwarePropertyDefaultOutputDevice] {
            var address = Self.address(selector)
            let block: AudioObjectPropertyListenerBlock = { [weak self] _, _ in
                MainActor.assumeIsolated { self?.soon() }
            }
            AudioObjectAddPropertyListenerBlock(AudioObjectID(kAudioObjectSystemObject), &address, .main, block)
            blocks.append((address, block))
        }
    }

    isolated deinit {
        for (address, block) in blocks {
            var a = address
            AudioObjectRemovePropertyListenerBlock(AudioObjectID(kAudioObjectSystemObject), &a, .main, block)
        }
    }

    /// A headset brings several changes at once: they count as one.
    private func soon() {
        pending?.cancel()
        pending = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(250))
            if !Task.isCancelled { self?.onChange?() }
        }
    }

    public func devices(_ direction: AudioDirection) -> [AudioDevice] {
        var address = Self.address(kAudioHardwarePropertyDevices)
        var size: UInt32 = 0
        let system = AudioObjectID(kAudioObjectSystemObject)
        guard AudioObjectGetPropertyDataSize(system, &address, 0, nil, &size) == noErr, size > 0 else { return [] }
        var ids = [AudioDeviceID](repeating: 0, count: Int(size) / MemoryLayout<AudioDeviceID>.size)
        guard AudioObjectGetPropertyData(system, &address, 0, nil, &size, &ids) == noErr else { return [] }
        return ids.compactMap { id in
            guard Self.hasStreams(id, direction), Self.canBeChosen(id, direction), !Self.isHidden(id) else { return nil }
            return Self.device(id)
        }
        .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    public func current(_ direction: AudioDirection) -> AudioDevice? {
        var address = Self.address(direction == .input ? kAudioHardwarePropertyDefaultInputDevice : kAudioHardwarePropertyDefaultOutputDevice)
        var id = AudioDeviceID(0)
        var size = UInt32(MemoryLayout<AudioDeviceID>.size)
        guard AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size, &id) == noErr, id != 0 else { return nil }
        return Self.device(id)
    }

    /// Core Audio's number for a device id (it changes between runs).
    public static func number(of uid: String) -> AudioDeviceID? {
        var address = address(kAudioHardwarePropertyTranslateUIDToDevice)
        var name = uid as CFString
        var id = AudioDeviceID(0)
        var size = UInt32(MemoryLayout<AudioDeviceID>.size)
        let status = withUnsafeMutablePointer(to: &name) { p in
            AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &address, UInt32(MemoryLayout<CFString>.size), p, &size, &id)
        }
        return status == noErr && id != 0 ? id : nil
    }

    private nonisolated static func address(_ selector: AudioObjectPropertySelector, _ scope: AudioObjectPropertyScope = kAudioObjectPropertyScopeGlobal) -> AudioObjectPropertyAddress {
        AudioObjectPropertyAddress(mSelector: selector, mScope: scope, mElement: kAudioObjectPropertyElementMain)
    }

    private static func hasStreams(_ id: AudioDeviceID, _ direction: AudioDirection) -> Bool {
        var a = address(kAudioDevicePropertyStreams, direction == .input ? kAudioDevicePropertyScopeInput : kAudioDevicePropertyScopeOutput)
        var size: UInt32 = 0
        return AudioObjectGetPropertyDataSize(id, &a, 0, nil, &size) == noErr && size > 0
    }

    /// Not the inner devices of other apps ("Microsoft Teams Audio"): the
    /// system does not offer them, and calls cannot use them.
    private static func canBeChosen(_ id: AudioDeviceID, _ direction: AudioDirection) -> Bool {
        var a = address(kAudioDevicePropertyDeviceCanBeDefaultDevice, direction == .input ? kAudioDevicePropertyScopeInput : kAudioDevicePropertyScopeOutput)
        var can: UInt32 = 0
        var size = UInt32(MemoryLayout<UInt32>.size)
        return AudioObjectGetPropertyData(id, &a, 0, nil, &size, &can) != noErr || can != 0
    }

    private static func isHidden(_ id: AudioDeviceID) -> Bool {
        var a = address(kAudioDevicePropertyIsHidden)
        var hidden: UInt32 = 0
        var size = UInt32(MemoryLayout<UInt32>.size)
        if AudioObjectGetPropertyData(id, &a, 0, nil, &size, &hidden) == noErr, hidden != 0 { return true }
        // Devices that voice processing makes for itself.
        return device(id).map { $0.id.hasPrefix("CADefaultDeviceAggregate") || $0.id.hasPrefix("VPAUAggregateAudioDevice") } ?? true
    }

    private static func device(_ id: AudioDeviceID) -> AudioDevice? {
        guard let uid = string(id, kAudioDevicePropertyDeviceUID), let name = string(id, kAudioObjectPropertyName) else { return nil }
        return AudioDevice(id: uid, name: name)
    }

    private static func string(_ id: AudioDeviceID, _ selector: AudioObjectPropertySelector) -> String? {
        var a = address(selector)
        var value: Unmanaged<CFString>?
        var size = UInt32(MemoryLayout<Unmanaged<CFString>?>.size)
        guard AudioObjectGetPropertyData(id, &a, 0, nil, &size, &value) == noErr else { return nil }
        return value?.takeRetainedValue() as String?
    }
}
#else
import AVFoundation
import UIKit

/// The iPhone's microphones and where sound goes, from the audio session.
/// iOS does not list speakers: it knows the built-in one and the current
/// route; every other one is picked in the system's own list
/// (`AudioRoutePicker`).
@MainActor
public final class SystemAudioHardware: AudioHardware {
    public static let speaker = AudioDevice(id: "acorn.speaker", name: String(localized: "Speaker (audio device)", defaultValue: "Speaker"))
    /// Held to the ear, as in a phone call.
    public static let receiver = AudioDevice(id: "acorn.receiver", name: String(localized: "iPhone at your ear"))

    public var onChange: (() -> Void)?
    private var token: (any NSObjectProtocol)?

    public init() {
        token = NotificationCenter.default.addObserver(forName: AVAudioSession.routeChangeNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.onChange?() }
        }
    }

    isolated deinit {
        if let token { NotificationCenter.default.removeObserver(token) }
    }

    public func devices(_ direction: AudioDirection) -> [AudioDevice] {
        switch direction {
        case .input:
            return (AVAudioSession.sharedInstance().availableInputs ?? []).map { AudioDevice(id: $0.uid, name: $0.portName) }
        case .output:
            return UIDevice.current.userInterfaceIdiom == .phone ? [Self.speaker, Self.receiver] : [Self.speaker]
        }
    }

    public func current(_ direction: AudioDirection) -> AudioDevice? {
        let route = AVAudioSession.sharedInstance().currentRoute
        let port = direction == .input ? route.inputs.first : route.outputs.first
        return port.map { AudioDevice(id: $0.uid, name: $0.portName) }
    }

    /// iOS lists the microphones only while the app is set up to record. This
    /// sets it up without starting anything.
    public static func offerMicrophones() {
        try? AVAudioSession.sharedInstance().setCategory(.playAndRecord, options: [.allowBluetoothHFP, .defaultToSpeaker])
    }

    /// Asks the session for the chosen devices. Call it while the session is
    /// set up for recording.
    public static func apply(_ devices: AudioDevices) {
        let session = AVAudioSession.sharedInstance()
        let input = devices.resolution(.input).device
        try? session.setPreferredInput(input.flatMap { d in session.availableInputs?.first { $0.uid == d.id } })
        if session.category == .playAndRecord {
            try? session.overrideOutputAudioPort(devices.choice(.output)?.id == speaker.id ? .speaker : .none)
        }
    }
}
#endif
