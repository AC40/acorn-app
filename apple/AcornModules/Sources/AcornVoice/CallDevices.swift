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

    init(_ devices: AudioDevices) { self.devices = devices }

    func start() {
        apply()
        guard token == nil else { return }
        token = devices.listen { [weak self] in self?.apply() }
    }

    func stop() {
        devices.stopListening(token)
        told = []
        token = nil
    }

    func apply() {
        // Checks with made-up devices never touch real ones.
        guard SpeechStandIn.current == nil else { return }
        let audio = AudioManager.shared
        #if os(macOS)
        // A lost device falls back to the system's at once; the call goes on.
        let input = pick(.input, audio.inputDevices, audio.defaultInputDevice)
        if audio.inputDevice.deviceId != input.deviceId { audio.inputDevice = input }
        let output = pick(.output, audio.outputDevices, audio.defaultOutputDevice)
        if audio.outputDevice.deviceId != output.deviceId { audio.outputDevice = output }
        #else
        let speaker = devices.outputChoice?.id != SystemAudioHardware.receiver.id
        if audio.isSpeakerOutputPreferred != speaker { audio.isSpeakerOutputPreferred = speaker }
        SystemAudioHardware.apply(devices)
        #endif
    }

    #if os(macOS)
    /// The chosen device, or the system's. Calls cannot use some devices that
    /// the Mac has, such as several speakers joined into one: say so.
    private func pick(_ direction: AudioDirection, _ list: [LiveKit.AudioDevice], _ automatic: LiveKit.AudioDevice) -> LiveKit.AudioDevice {
        guard let wanted = devices.resolution(direction).device else { return automatic }
        if let id = Self.match(wanted, in: list.map { ($0.deviceId, $0.name) }), let found = list.first(where: { $0.deviceId == id }) { return found }
        if told.insert(wanted.id).inserted { devices.say(Self.unusable(wanted.name, instead: automatic.name)) }
        return automatic
    }
    #endif

    nonisolated static func unusable(_ name: String, instead: String) -> String {
        "\(name) does not work in calls. Using \(instead.isEmpty ? "the one of the system" : instead)."
    }

    /// LiveKit's id of a device: the same id, else the only one of that name.
    nonisolated static func match(_ wanted: AcornSpeech.AudioDevice?, in list: [(id: String, name: String)]) -> String? {
        guard let wanted else { return nil }
        if let same = list.first(where: { $0.id == wanted.id }) { return same.id }
        let named = list.filter { $0.name == wanted.name }
        return named.count == 1 ? named[0].id : nil
    }
}
