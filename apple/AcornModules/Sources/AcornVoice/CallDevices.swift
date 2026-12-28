import AcornSpeech
import Foundation
import LiveKit

@MainActor
final class CallDevices {
    private let devices: AudioDevices
    private var token: UUID?
    private var told: Set<String> = []

    var isPhoneCall = false
    private var applied: [AcornSpeech.AudioDevice?] = []
    private var choices: [AcornSpeech.AudioDevice?] { AudioDirection.allCases.map(devices.choice) }

    init(_ devices: AudioDevices) { self.devices = devices }

    func start() {
        apply()
        guard token == nil else { return }
        token = devices.listen { [weak self] in self?.changed() }
    }

    func stop() {
        devices.stopListening(token)
        told = []
        token = nil
        isPhoneCall = false
    }

    private func changed() {
        if isPhoneCall, applied == choices { return }
        apply()
    }

    func apply() {
        guard !devices.areMadeUp else { return }
        let audio = AudioManager.shared
        #if os(macOS)
        let input = pick(.input, audio.inputDevices, audio.defaultInputDevice)
        if audio.inputDevice.deviceId != input.deviceId { audio.inputDevice = input }
        let output = pick(.output, audio.outputDevices, audio.defaultOutputDevice)
        if audio.outputDevice.deviceId != output.deviceId { audio.outputDevice = output }
        #else
        let speaker = devices.choice(.output)?.id != SystemAudioHardware.receiver.id
        if audio.isSpeakerOutputPreferred != speaker {
            audio.isSpeakerOutputPreferred = speaker
            if isPhoneCall { try? RoomSound.configure() }
        }
        applied = choices
        SystemAudioHardware.apply(devices)
        #endif
    }

    #if os(macOS)
    private func pick(_ direction: AudioDirection, _ list: [LiveKit.AudioDevice], _ automatic: LiveKit.AudioDevice) -> LiveKit.AudioDevice {
        guard let wanted = devices.resolution(direction).device else { return automatic }
        if let found = Self.find(wanted, in: list) { return found }
        if told.insert(wanted.id).inserted { devices.say(Self.unusable(wanted.name, instead: automatic.name)) }
        return automatic
    }
    #endif

    static func find(_ wanted: AcornSpeech.AudioDevice, in list: [LiveKit.AudioDevice]) -> LiveKit.AudioDevice? {
        let known = AudioDevices.resolve(choice: wanted, available: list.map { .init(id: $0.deviceId, name: $0.name) }).device
        return known.flatMap { d in list.first { $0.deviceId == d.id } }
    }

    nonisolated static func unusable(_ name: String, instead: String) -> String {
        instead.isEmpty ? String(localized: "\(name) does not work in calls. Using the one of the system.") : String(localized: "\(name) does not work in calls. Using \(instead).")
    }
}
