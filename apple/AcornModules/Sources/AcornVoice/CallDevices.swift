import AcornSpeech
import Foundation
import LiveKit

/// Gives LiveKit the microphone and speaker the user chose, at the start of a
/// call and each time a choice or a device changes while it runs.
@MainActor
final class CallDevices {
    private let devices: AudioDevices
    private var token: UUID?
    /// Devices the user was told about in this call.
    private var told: Set<String> = []

    /// The sound of a phone call belongs to the system, and its own list of
    /// speakers is on the call. So only a new choice in Acorn counts then,
    /// not each change of the devices.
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
        // A lost device falls back to the system's at once; the call goes on.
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
    /// The chosen device, or the system's. Calls cannot use some devices that
    /// the Mac has, such as several speakers joined into one: say so.
    private func pick(_ direction: AudioDirection, _ list: [LiveKit.AudioDevice], _ automatic: LiveKit.AudioDevice) -> LiveKit.AudioDevice {
        guard let wanted = devices.resolution(direction).device else { return automatic }
        if let found = Self.find(wanted, in: list) { return found }
        if told.insert(wanted.id).inserted { devices.say(Self.unusable(wanted.name, instead: automatic.name)) }
        return automatic
    }
    #endif

    /// The same device in LiveKit's list. Its ids are those of the system.
    static func find(_ wanted: AcornSpeech.AudioDevice, in list: [LiveKit.AudioDevice]) -> LiveKit.AudioDevice? {
        let known = AudioDevices.resolve(choice: wanted, available: list.map { .init(id: $0.deviceId, name: $0.name) }).device
        return known.flatMap { d in list.first { $0.deviceId == d.id } }
    }

    nonisolated static func unusable(_ name: String, instead: String) -> String {
        instead.isEmpty ? String(localized: "\(name) does not work in calls. Using the one of the system.") : String(localized: "\(name) does not work in calls. Using \(instead).")
    }
}
